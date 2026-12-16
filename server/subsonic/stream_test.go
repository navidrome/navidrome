package subsonic

import (
	"bytes"
	"io"
	"net/http/httptest"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/stream"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Download", func() {
	DescribeTable("names a song download",
		func(artist, disposition string) {
			conf.Update(func(c *conf.Options) { c.EnableDownloads = true })
			ds := persistence.New(db.Db())
			persistencetest.PutMediaFiles(GinkgoT().Context(), ds, model.MediaFiles{{ID: "song-1", Title: "Disturbing Paradise", Artist: artist}}...)
			streamer := &fakeMediaStreamer{newStream: func(mf *model.MediaFile) *stream.Stream {
				return stream.NewStream(mf, "flac", 0, io.NopCloser(bytes.NewReader(nil)))
			}}
			router := New(ds, nil, streamer, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, &mockTranscodeDecision{}, nil)
			w := httptest.NewRecorder()

			_, err := router.Download(w, newGetRequest("id=song-1"))

			Expect(err).ToNot(HaveOccurred())
			Expect(w.Header().Get("Content-Disposition")).To(Equal(disposition))
		},
		Entry("as Artist - Title", "Ueberrest", `attachment; filename="Ueberrest - Disturbing Paradise.flac"`),
		Entry("with only the title when the song has no artist tag", consts.UnknownArtist, `attachment; filename="Disturbing Paradise.flac"`),
	)
})
