package persistence

import (
	"maps"
	"slices"

	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// Deleting a parent row looks up its children by the foreign key, once per deleted row. Without an index
// leading with that column, each lookup scans the whole child table.
var _ = Describe("Foreign key indexes", func() {
	// child table.column -> why it needs no index
	exceptions := map[string]string{
		"album.library_id":              "libraries are rarely deleted",
		"folder.library_id":             "libraries are rarely deleted",
		"media_file.library_id":         "libraries are rarely deleted",
		"library_artist.artist_id":      "few libraries, so SQLite skip-scans the (library_id, artist_id) key",
		"player.user_id":                "users are rarely deleted",
		"playlist.owner_id":             "users are rarely deleted",
		"playqueue.user_id":             "users are rarely deleted",
		"share.user_id":                 "users are rarely deleted",
		"scrobble_buffer.media_file_id": "holds only the scrobbles not sent yet",
		"playlist_fields.playlist_id":   "nothing writes this table",
	}

	It("has an index leading with every foreign key column, or a reason it needs none", func() {
		unindexed, err := sqlb.Expr(`
			SELECT m.name || '.' || f."from" FROM sqlite_master m JOIN pragma_foreign_key_list(m.name) f
			WHERE m.type = 'table' AND NOT EXISTS (
				SELECT 1 FROM pragma_index_list(m.name) l JOIN pragma_index_info(l.name) i
				WHERE i.seqno = 0 AND i.name = f."from")`).Column[string](GinkgoT().Context(), testDB())
		Expect(err).ToNot(HaveOccurred())
		Expect(unindexed).To(ConsistOf(slices.Collect(maps.Keys(exceptions))),
			"index each new foreign key column, or add it to exceptions with the reason. Remove exceptions that now have an index")
	})
})
