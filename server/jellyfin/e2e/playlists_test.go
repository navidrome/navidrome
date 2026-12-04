package e2e

import (
	"bytes"
	"image"
	jpeglib "image/jpeg"
	"net/http"
	"net/url"
	"os"

	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/server/jellyfin/dto"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Playlists", func() {
	BeforeEach(func() { setupTestDB() })

	playlistItems := func(plID string) dto.QueryResult {
		return queryResult(get("/Playlists/" + enc(plID) + "/Items"))
	}
	order := func(plID string) []string { return names(playlistItems(plID).Items) }

	createWith := func(body string) string { return createPlaylistBodyAs(adminUser, body) }
	openAccess := func(plID string) bool {
		var info dto.PlaylistInfo
		parseInto(get("/Playlists/"+enc(plID)), &info)
		return info.OpenAccess
	}

	Describe("create", func() {
		It("creates an empty playlist", func() {
			plID := createPlaylist("Empty", nil)
			var info dto.PlaylistInfo
			parseInto(get("/Playlists/"+enc(plID)), &info)
			Expect(info.OpenAccess).To(BeFalse(), "a playlist created without IsPublic stays private")
			Expect(info.Shares).To(BeEmpty())
			Expect(info.ItemIds).To(BeEmpty())
		})

		It("creates a playlist from song ids", func() {
			plID := createPlaylist("Songs", []string{enc(songID("Come Together")), enc(songID("So What"))})
			Expect(playlistItems(plID).TotalRecordCount).To(Equal(2))
		})

		It("expands an album id into its tracks", func() {
			plID := createPlaylist("From Album", []string{enc(albumID("Abbey Road"))})
			q := playlistItems(plID)
			Expect(q.TotalRecordCount).To(Equal(2))
			Expect(names(q.Items)).To(ConsistOf("Come Together", "Something"))
		})

		It("expands an artist id into its tracks", func() {
			plID := createPlaylist("From Artist", []string{enc(artistID("The Beatles"))})
			Expect(playlistItems(plID).TotalRecordCount).To(Equal(3)) // Abbey Road (2) + Help! (1)
		})

		It("creates a public playlist when the client sends IsPublic true", func() {
			Expect(openAccess(createWith(`{"Name":"Public","Ids":[],"IsPublic":true}`))).To(BeTrue())
		})

		It("creates a private playlist when the client sends IsPublic false", func() {
			Expect(openAccess(createWith(`{"Name":"Private","Ids":[],"IsPublic":false}`))).To(BeFalse())
		})

		// dto.DecodeIDs is all-or-nothing: a malformed entry must 404 the whole request, not get
		// dropped while the well-formed entries are still used to create a playlist.
		It("404s when one of the Ids is malformed, without creating a playlist", func() {
			before, err := ds.Playlist().CountAll(ctx)
			Expect(err).ToNot(HaveOccurred())

			body := `{"Name":"ShouldNotExist","Ids":["` + enc(songID("So What")) + `","not-a-valid-id"]}`
			Expect(post("/Playlists", body).Code).To(Equal(http.StatusNotFound))

			after, err := ds.Playlist().CountAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(after).To(Equal(before))
		})
	})

	Describe("items", func() {
		It("tags each entry with a PlaylistItemId", func() {
			plID := createPlaylist("Tagged", []string{enc(songID("Help!"))})
			q := playlistItems(plID)
			Expect(q.Items).To(HaveLen(1))
			Expect(q.Items[0].Type).To(Equal("Audio"))
			Expect(q.Items[0].PlaylistItemId).ToNot(BeEmpty())
		})
	})

	Describe("add and remove", func() {
		It("adds a song by id", func() {
			plID := createPlaylist("Add", nil)
			Expect(post("/Playlists/"+enc(plID)+"/Items?ids="+enc(songID("So What")), "").Code).To(Equal(http.StatusNoContent))
			Expect(playlistItems(plID).TotalRecordCount).To(Equal(1))
		})

		It("adds an album (expanding to its tracks)", func() {
			plID := createPlaylist("AddAlbum", []string{enc(songID("So What"))})
			post("/Playlists/"+enc(plID)+"/Items?ids="+enc(albumID("Abbey Road")), "")
			Expect(playlistItems(plID).TotalRecordCount).To(Equal(3)) // 1 + Abbey Road (2)
		})

		// Jellify's @jellyfin/sdk serializes id arrays as repeated params (ids=X&ids=Y), not a
		// comma-joined value; all ids must be added, not just the first.
		It("adds multiple songs sent as repeated ids params", func() {
			plID := createPlaylist("Multi", nil)
			url := "/Playlists/" + enc(plID) + "/Items?ids=" + enc(songID("So What")) +
				"&ids=" + enc(songID("Come Together")) + "&ids=" + enc(songID("Help!"))
			Expect(post(url, "").Code).To(Equal(http.StatusNoContent))
			Expect(playlistItems(plID).TotalRecordCount).To(Equal(3))
		})

		It("404s when one of the ids to add is malformed, without adding any track", func() {
			plID := createPlaylist("AddMalformed", nil)
			url := "/Playlists/" + enc(plID) + "/Items?ids=" + enc(songID("So What")) + ",not-a-valid-id"
			Expect(post(url, "").Code).To(Equal(http.StatusNotFound))
			Expect(playlistItems(plID).TotalRecordCount).To(BeZero())
		})

		Describe("at a position", func() {
			var plID string
			addAt := func(position string, ids ...string) {
				q := url.Values{"position": {position}}
				for _, id := range ids {
					q.Add("ids", enc(id))
				}
				Expect(post("/Playlists/"+enc(plID)+"/Items?"+q.Encode(), "").Code).To(Equal(http.StatusNoContent))
			}
			BeforeEach(func() {
				plID = createPlaylist("Insert", []string{enc(songID("Come Together")), enc(songID("Something"))})
			})

			DescribeTable("inserts at Jellyfin's zero-based position",
				func(position string, want []string) {
					addAt(position, songID("So What"), songID("Help!"))
					Expect(order(plID)).To(Equal(want))
				},
				Entry("in the middle", "1", []string{"Come Together", "So What", "Help!", "Something"}),
				Entry("first, for zero or less", "-3", []string{"So What", "Help!", "Come Together", "Something"}),
				Entry("last, past the end", "9", []string{"Come Together", "Something", "So What", "Help!"}),
			)

			It("keeps an expanded album's track order", func() {
				albumOrder := order(createPlaylist("Album", []string{enc(albumID("Abbey Road"))}))
				addAt("1", albumID("Abbey Road"))
				Expect(order(plID)).To(Equal(append(append([]string{"Come Together"}, albumOrder...), "Something")))
			})
		})

		It("removes an entry by its PlaylistItemId", func() {
			plID := createPlaylist("Remove", []string{enc(songID("Come Together")), enc(songID("Something"))})
			entryID := playlistItems(plID).Items[0].PlaylistItemId
			Expect(del("/Playlists/" + enc(plID) + "/Items?entryIds=" + entryID).Code).To(Equal(http.StatusNoContent))
			Expect(playlistItems(plID).TotalRecordCount).To(Equal(1))
		})

		It("removes multiple entries sent as repeated entryIds params", func() {
			plID := createPlaylist("MultiRemove", []string{enc(songID("Come Together")), enc(songID("Something")), enc(songID("So What"))})
			items := playlistItems(plID).Items
			url := "/Playlists/" + enc(plID) + "/Items?entryIds=" + items[0].PlaylistItemId + "&entryIds=" + items[1].PlaylistItemId
			Expect(del(url).Code).To(Equal(http.StatusNoContent))
			Expect(playlistItems(plID).TotalRecordCount).To(Equal(1))
		})
	})

	Describe("move", func() {
		move := func(u model.User, plID, entryID string, newIndex string) int {
			return jReq(u, "POST", "/Playlists/"+enc(plID)+"/Items/"+entryID+"/Move/"+newIndex, "").Code
		}
		var plID string
		var entries []dto.BaseItemDto
		BeforeEach(func() {
			plID = createPlaylist("Move", []string{enc(songID("Come Together")), enc(songID("Something")), enc(songID("So What"))})
			entries = playlistItems(plID).Items
		})

		DescribeTable("moves an entry to Jellyfin's zero-based index",
			func(entry int, newIndex string, want []string) {
				Expect(move(adminUser, plID, entries[entry].PlaylistItemId, newIndex)).To(Equal(http.StatusNoContent))
				Expect(order(plID)).To(Equal(want))
				var positions []string
				for _, it := range playlistItems(plID).Items {
					positions = append(positions, it.PlaylistItemId)
				}
				Expect(positions).To(Equal([]string{dto.EncodePlaylistEntryID("1"), dto.EncodePlaylistEntryID("2"), dto.EncodePlaylistEntryID("3")}))
			},
			Entry("towards the end", 0, "2", []string{"Something", "So What", "Come Together"}),
			Entry("towards the start", 2, "0", []string{"So What", "Come Together", "Something"}),
			Entry("to the end, past the last index", 0, "99", []string{"Something", "So What", "Come Together"}),
			Entry("to the end, for the largest int", 0, "9223372036854775807", []string{"Something", "So What", "Come Together"}),
		)

		It("ignores an entry that is not in the playlist", func() {
			Expect(move(adminUser, plID, dto.EncodePlaylistEntryID("42"), "0")).To(Equal(http.StatusNoContent))
			Expect(order(plID)).To(Equal([]string{"Come Together", "Something", "So What"}))
		})

		It("404s on a malformed entry id", func() {
			Expect(move(adminUser, plID, enc(songID("So What")), "0")).To(Equal(http.StatusNotFound))
		})

		It("hides another user's private playlist", func() {
			Expect(move(regularUser, plID, entries[0].PlaylistItemId, "2")).To(Equal(http.StatusNotFound))
			Expect(order(plID)).To(Equal([]string{"Come Together", "Something", "So What"}))
		})

		It("forbids a non-owner on a public playlist", func() {
			Expect(post("/Playlists/"+enc(plID), `{"Name":"Move","IsPublic":true}`).Code).To(Equal(http.StatusNoContent))
			Expect(move(regularUser, plID, entries[0].PlaylistItemId, "2")).To(Equal(http.StatusForbidden))
			Expect(order(plID)).To(Equal([]string{"Come Together", "Something", "So What"}))
		})

		It("rejects a negative index", func() {
			Expect(move(adminUser, plID, entries[0].PlaylistItemId, "-1")).To(Equal(http.StatusBadRequest))
		})
	})

	Describe("users", func() {
		It("reports the current user as an editor", func() {
			plID := createPlaylist("Perms", nil)
			var perms []dto.PlaylistUserPermissions
			parseInto(get("/Playlists/"+enc(plID)+"/Users"), &perms)
			Expect(perms).To(HaveLen(1))
			Expect(perms[0].UserId).To(Equal(enc(testID("admin-1"))))
			Expect(perms[0].CanEdit).To(BeTrue())
		})

		DescribeTable("reports CanEdit as the write path enforces it on a public playlist",
			func(owner, caller *model.User, canEdit bool, writeStatus int) {
				plID := createPlaylistBodyAs(*owner, `{"Name":"Shared","IsPublic":true}`)

				var perms []dto.PlaylistUserPermissions
				parseInto(getAs(*caller, "/Playlists/"+enc(plID)+"/Users"), &perms)
				Expect(perms).To(Equal([]dto.PlaylistUserPermissions{{UserId: enc(caller.ID), CanEdit: canEdit}}))

				var perm dto.PlaylistUserPermissions
				parseInto(getAs(*caller, "/Playlists/"+enc(plID)+"/Users/"+enc(caller.ID)), &perm)
				Expect(perm).To(Equal(dto.PlaylistUserPermissions{UserId: enc(caller.ID), CanEdit: canEdit}))

				body := `{"Ids":["` + enc(songID("So What")) + `"]}`
				Expect(postAs(*caller, "/Playlists/"+enc(plID), body).Code).To(Equal(writeStatus))
			},
			Entry("owner", &regularUser, &regularUser, true, http.StatusNoContent),
			Entry("admin who is not the owner", &regularUser, &adminUser, true, http.StatusNoContent),
			Entry("regular user who is not the owner", &adminUser, &regularUser, false, http.StatusForbidden),
		)

		It("answers for the caller when asked about another user", func() {
			plID := createPlaylistBodyAs(adminUser, `{"Name":"Shared","IsPublic":true}`)
			var perm dto.PlaylistUserPermissions
			parseInto(getAs(regularUser, "/Playlists/"+enc(plID)+"/Users/"+enc(adminUser.ID)), &perm)
			Expect(perm).To(Equal(dto.PlaylistUserPermissions{UserId: enc(regularUser.ID), CanEdit: false}))
		})
	})

	Describe("listing", func() {
		It("lists a created playlist advertising a Primary image tag", func() {
			createPlaylist("Listed", nil)
			q := queryResult(get("/Items?IncludeItemTypes=Playlist&Recursive=true"))
			Expect(q.TotalRecordCount).To(Equal(1))
			Expect(q.Items[0].Name).To(Equal("Listed"))
			Expect(q.Items[0].ImageTags).To(HaveKey("Primary"))
		})

		It("sorts playlists by name when SortBy=SortName", func() {
			createPlaylist("Charlie", nil)
			createPlaylist("Alpha", nil)
			createPlaylist("Bravo", nil)
			q := queryResult(get("/Items?IncludeItemTypes=Playlist&Recursive=true&SortBy=SortName"))
			Expect(names(q.Items)).To(Equal([]string{"Alpha", "Bravo", "Charlie"}))
		})
	})

	// Jellify resolves the "playlists library" via a ManualPlaylistsFolder query, then lists
	// playlists with ParentId set to that folder's id (no IncludeItemTypes). Without a folder item
	// whose CollectionType is "playlists", its query resolves undefined and React Query retries in a
	// backoff loop that stalls the home screen.
	Describe("playlists library folder (ManualPlaylistsFolder)", func() {
		It("returns a synthetic playlists folder with CollectionType=playlists", func() {
			q := queryResult(get("/Items?includeItemTypes=ManualPlaylistsFolder&excludeItemTypes=CollectionFolder"))
			Expect(q.Items).To(HaveLen(1))
			Expect(q.Items[0].CollectionType).To(Equal("playlists"))
			Expect(q.Items[0].Id).To(Equal(dto.PlaylistsFolderGUID))
		})

		It("lists the user's playlists when browsing the folder by ParentId (no IncludeItemTypes)", func() {
			createPlaylist("My Mix", nil)
			q := queryResult(get("/Items?parentId=" + dto.PlaylistsFolderGUID))
			Expect(names(q.Items)).To(ContainElement("My Mix"))
			Expect(q.Items[0].Type).To(Equal("Playlist"))
			// Jellify keeps only playlists whose Path contains "data".
			Expect(q.Items[0].Path).To(ContainSubstring("data"))
		})

		It("resolves the synthetic playlists folder by its own advertised id", func() {
			var item dto.BaseItemDto
			parseInto(get("/Items/"+dto.PlaylistsFolderGUID), &item)
			Expect(item.Type).To(Equal("ManualPlaylistsFolder"))
			Expect(item.CollectionType).To(Equal("playlists"))
			Expect(item.Id).To(Equal(dto.PlaylistsFolderGUID))
		})
	})

	// Real Jellyfin returns a playlist's children for /Items?ParentId=<playlistId> with no
	// IncludeItemTypes; generic clients (not Finamp/Jellify) browse playlists this way.
	Describe("browsing a playlist via the generic /Items path", func() {
		It("lists the playlist's tracks for a typeless ParentId query", func() {
			plID := createPlaylist("Browse Me", []string{enc(songID("Come Together")), enc(songID("So What"))})
			q := queryResult(get("/Items?parentId=" + enc(plID)))
			Expect(q.TotalRecordCount).To(Equal(2))
			Expect(names(q.Items)).To(ConsistOf("Come Together", "So What"))
			Expect(q.Items[0].Type).To(Equal("Audio"))
		})

		It("pages the playlist's tracks", func() {
			plID := createPlaylist("Browse Paged", []string{enc(songID("Come Together")), enc(songID("So What"))})
			q := queryResult(get("/Items?parentId=" + enc(plID) + "&startIndex=1&limit=1"))
			Expect(q.Items).To(HaveLen(1))
			Expect(q.TotalRecordCount).To(Equal(2))
		})

		// Jellify opens a playlist with ParentId=<playlist>&IncludeItemTypes=Audio&Recursive=false.
		// The playlist id must resolve to its tracks, not be treated as an album id (which returns none).
		It("lists the playlist's tracks even when IncludeItemTypes=Audio is set", func() {
			plID := createPlaylist("Typed Browse", []string{enc(songID("Come Together")), enc(songID("So What"))})
			q := queryResult(get("/Items?parentId=" + enc(plID) + "&includeItemTypes=Audio&recursive=false"))
			Expect(q.TotalRecordCount).To(Equal(2))
			Expect(names(q.Items)).To(ConsistOf("Come Together", "So What"))
		})
	})

	Describe("cover art", func() {
		// A real (decodable) image: the upload endpoint validates by decoding, like the native one.
		var jpeg []byte
		BeforeEach(func() {
			var buf bytes.Buffer
			Expect(jpeglib.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1)), nil)).To(Succeed())
			jpeg = buf.Bytes()
		})

		It("uploads and removes a playlist cover", func() {
			plID := createPlaylist("Cover", nil)

			Expect(upload(adminUser, "/Items/"+enc(plID)+"/Images/Primary", "image/jpeg", jpeg).Code).
				To(Equal(http.StatusNoContent))

			pls, err := ds.Playlist().Get(ctx, plID)
			Expect(err).ToNot(HaveOccurred())
			Expect(pls.UploadedImage).ToNot(BeEmpty())
			_, statErr := os.Stat(pls.UploadedImagePath())
			Expect(statErr).ToNot(HaveOccurred(), "cover file should exist on disk")

			Expect(del("/Items/" + enc(plID) + "/Images/Primary").Code).To(Equal(http.StatusNoContent))
			pls, _ = ds.Playlist().Get(ctx, plID)
			Expect(pls.UploadedImage).To(BeEmpty())
		})

		It("forbids a non-owner from setting a public playlist's cover", func() {
			plID := createWith(`{"Name":"Public Cover","IsPublic":true}`)

			Expect(upload(regularUser, "/Items/"+enc(plID)+"/Images/Primary", "image/jpeg", jpeg).Code).
				To(Equal(http.StatusForbidden))

			pls, err := ds.Playlist().Get(ctx, plID)
			Expect(err).ToNot(HaveOccurred())
			Expect(pls.UploadedImage).To(BeEmpty())
		})

		It("forbids a non-owner from removing a public playlist's cover", func() {
			plID := createWith(`{"Name":"Public Cover","IsPublic":true}`)
			Expect(upload(adminUser, "/Items/"+enc(plID)+"/Images/Primary", "image/jpeg", jpeg).Code).
				To(Equal(http.StatusNoContent))

			Expect(delAs(regularUser, "/Items/"+enc(plID)+"/Images/Primary").Code).To(Equal(http.StatusForbidden))

			pls, err := ds.Playlist().Get(ctx, plID)
			Expect(err).ToNot(HaveOccurred())
			Expect(pls.UploadedImage).ToNot(BeEmpty())
		})

		It("rejects cover upload for a non-playlist item", func() {
			Expect(upload(adminUser, "/Items/"+enc(albumID("IV"))+"/Images/Primary", "image/jpeg", jpeg).Code).
				To(Equal(http.StatusNotImplemented))
		})

		// An upload must clear the resolved artwork state, or clients keep serving the stale cover
		// from their tag-keyed cache until the next scan.
		It("clears the resolved image tag after a cover upload", func() {
			plID := createPlaylist("Cover Tag", nil)
			Expect(ds.Artwork().PutItemArtwork(ctx, &model.ItemArtwork{
				ItemKind: model.KindPlaylistArtwork.Prefix(), ItemID: plID, Hash: "1111111111111111",
			})).To(Succeed())

			imageTag := func() string {
				q := queryResult(get("/Items?ids=" + enc(plID)))
				Expect(q.Items).To(HaveLen(1))
				return q.Items[0].ImageTags["Primary"]
			}
			Expect(imageTag()).To(Equal("1111111111111111"))

			Expect(upload(adminUser, "/Items/"+enc(plID)+"/Images/Primary", "image/jpeg", jpeg).Code).
				To(Equal(http.StatusNoContent))

			// The upload re-queues resolution instead of resolving inline, so the tag goes bare.
			Expect(imageTag()).ToNot(Equal("1111111111111111"))
		})
	})

	Describe("update", func() {
		It("404s when one of the replacement Ids is malformed, leaving the track list unchanged", func() {
			plID := createPlaylist("UpdateMalformed", []string{enc(songID("Come Together"))})
			body := `{"Ids":["` + enc(songID("So What")) + `","not-a-valid-id"]}`
			Expect(post("/Playlists/"+enc(plID), body).Code).To(Equal(http.StatusNotFound))
			q := playlistItems(plID)
			Expect(q.TotalRecordCount).To(Equal(1))
			Expect(names(q.Items)).To(ConsistOf("Come Together"))
		})

		It("makes a playlist public", func() {
			plID := createPlaylist("Make Public", nil)
			Expect(post("/Playlists/"+enc(plID), `{"Name":"Make Public","IsPublic":true}`).Code).To(Equal(http.StatusNoContent))
			Expect(openAccess(plID)).To(BeTrue())
			// Now visible to other users.
			Expect(queryResult(getAs(regularUser, "/Items?IncludeItemTypes=Playlist&Recursive=true")).TotalRecordCount).To(Equal(1))
		})

		It("renames a playlist", func() {
			plID := createPlaylist("Old Name", nil)
			Expect(post("/Playlists/"+enc(plID), `{"Name":"New Name"}`).Code).To(Equal(http.StatusNoContent))
			pls, _ := ds.Playlist().Get(ctx, plID)
			Expect(pls.Name).To(Equal("New Name"))
		})

		It("replaces the track list when Ids are provided", func() {
			plID := createPlaylist("Reorder", []string{enc(songID("Come Together")), enc(songID("Something"))})
			// Replace with a single different track.
			Expect(post("/Playlists/"+enc(plID), `{"Ids":["`+enc(songID("So What"))+`"]}`).Code).To(Equal(http.StatusNoContent))
			q := playlistItems(plID)
			Expect(q.TotalRecordCount).To(Equal(1))
			Expect(q.Items[0].Name).To(Equal("So What"))
		})

		It("clears the track list when an explicit empty Ids array is sent", func() {
			plID := createPlaylist("Clear Me", []string{enc(songID("Come Together")), enc(songID("Something"))})
			Expect(post("/Playlists/"+enc(plID), `{"Ids":[]}`).Code).To(Equal(http.StatusNoContent))
			Expect(playlistItems(plID).TotalRecordCount).To(Equal(0))
		})

		It("leaves the track list intact when Ids is omitted (metadata-only update)", func() {
			plID := createPlaylist("Keep Tracks", []string{enc(songID("Come Together")), enc(songID("Something"))})
			Expect(post("/Playlists/"+enc(plID), `{"Name":"Renamed"}`).Code).To(Equal(http.StatusNoContent))
			Expect(playlistItems(plID).TotalRecordCount).To(Equal(2))
		})

		It("applies Name and IsPublic sent together with a track replacement", func() {
			plID := createPlaylist("Combo", []string{enc(songID("Come Together"))})
			body := `{"Name":"Combo Renamed","IsPublic":true,"Ids":["` + enc(songID("So What")) + `"]}`
			Expect(post("/Playlists/"+enc(plID), body).Code).To(Equal(http.StatusNoContent))
			q := playlistItems(plID)
			Expect(q.TotalRecordCount).To(Equal(1))
			Expect(q.Items[0].Name).To(Equal("So What"))
			pls, _ := ds.Playlist().Get(ctx, plID)
			Expect(pls.Name).To(Equal("Combo Renamed"))
			Expect(pls.Public).To(BeTrue())
		})

		It("forbids a non-owner from updating a public playlist", func() {
			plID := createPlaylist("Owned", nil)
			post("/Playlists/"+enc(plID), `{"IsPublic":true}`) // make it visible to the regular user
			Expect(postAs(regularUser, "/Playlists/"+enc(plID), `{"Name":"Hijacked"}`).Code).To(Equal(http.StatusForbidden))
		})

		// An id that decodes to "" would tell Create to make a new playlist instead of updating one —
		// itemIDParam must 404 before that decode ever runs, not silently create one.
		It("404s for a malformed playlist id, without creating a playlist", func() {
			before, err := ds.Playlist().CountAll(ctx)
			Expect(err).ToNot(HaveOccurred())

			w := post("/Playlists/00000000000000000000000000000000", `{"Ids":["`+enc(songID("So What"))+`"]}`)
			Expect(w.Code).To(Equal(http.StatusNotFound))

			after, err := ds.Playlist().CountAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(after).To(Equal(before))
		})
	})

	Describe("delete", func() {
		It("deletes a playlist", func() {
			plID := createPlaylist("ToDelete", nil)
			Expect(del("/Items/" + enc(plID)).Code).To(Equal(http.StatusNoContent))
			Expect(queryResult(get("/Items?IncludeItemTypes=Playlist&Recursive=true")).TotalRecordCount).To(Equal(0))
		})

		It("returns 404 when deleting a non-playlist item", func() {
			Expect(del("/Items/" + enc(albumID("IV"))).Code).To(Equal(http.StatusNotFound))
		})
	})
})
