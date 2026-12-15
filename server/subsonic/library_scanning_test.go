package subsonic

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"

	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/server/subsonic/responses"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("LibraryScanning", func() {
	var ctx context.Context
	var api *Router
	var ms *tests.MockScanner
	var ds model.DataStore

	putSecondLibrary := func(name, path string) {
		GinkgoHelper()
		Expect(ds.Library().Put(ctx, &model.Library{ID: 2, Name: name, Path: path})).To(Succeed())
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		ms = tests.NewMockScanner()
		ds = persistence.New(db.Db())
		putUsers(ctx, ds, model.User{ID: "admin-id", UserName: "admin", IsAdmin: true})
		api = &Router{scanner: ms, ds: ds}
	})

	Describe("StartScan", func() {
		startScan := func(query string) (*responses.Subsonic, error) {
			userCtx := request.WithUser(ctx, model.User{ID: "admin-id", IsAdmin: true})
			r := httptest.NewRequestWithContext(userCtx, http.MethodGet, "/rest/startScan"+query, nil)
			return api.StartScan(r)
		}
		scanFoldersTargets := func() []model.ScanTarget {
			Eventually(ms.GetScanFoldersCallCount).Should(BeNumerically(">", 0))
			calls := ms.GetScanFoldersCalls()
			Expect(calls).To(HaveLen(1))
			return calls[0].Targets
		}

		DescribeTable("triggers a full library scan",
			func(query string, fullScan bool) {
				_, err := startScan(query)
				Expect(err).ToNot(HaveOccurred())

				Eventually(ms.GetScanAllCallCount).Should(BeNumerically(">", 0))
				calls := ms.GetScanAllCalls()
				Expect(calls).To(HaveLen(1))
				Expect(calls[0].FullScan).To(Equal(fullScan))
			},
			Entry("with no parameters", "", false),
			Entry("with fullScan=true", "?fullScan=true", true),
		)

		It("triggers a selective scan with multiple target parameters", func() {
			putSecondLibrary("Library 2", "/music2")

			_, err := startScan("?target=1:Music/Reggae&target=2:Classical/Bach")
			Expect(err).ToNot(HaveOccurred())

			Expect(scanFoldersTargets()).To(Equal([]model.ScanTarget{
				{LibraryID: 1, FolderPath: "Music/Reggae"},
				{LibraryID: 2, FolderPath: "Classical/Bach"},
			}))
		})

		It("triggers a selective full scan with target and fullScan parameters", func() {
			_, err := startScan("?target=1:Music/Jazz&fullScan=true")
			Expect(err).ToNot(HaveOccurred())

			Expect(scanFoldersTargets()).To(HaveLen(1))
			Expect(ms.GetScanFoldersCalls()[0].FullScan).To(BeTrue())
		})

		DescribeTable("rejects invalid targets",
			func(query string, code int32) {
				putSecondLibrary("Library 2", "/music2")

				response, err := startScan(query)
				Expect(response).To(BeNil())
				var subErr subError
				Expect(errors.As(err, &subErr)).To(BeTrue())
				Expect(subErr.code).To(Equal(code))
			},
			Entry("invalid target format", "?target=1MusicRock", responses.ErrorGeneric),
			Entry("invalid library ID", "?target=0:Music/Rock", responses.ErrorGeneric),
			Entry("library that does not exist", "?target=999:Music/Rock", responses.ErrorDataNotFound),
		)

		It("calls ScanAll when single library with empty path and only one library exists", func() {
			_, err := startScan("?target=1:")
			Expect(err).ToNot(HaveOccurred())

			Eventually(ms.GetScanAllCallCount).Should(BeNumerically(">", 0))
			Expect(ms.GetScanFoldersCallCount()).To(Equal(0))
		})

		It("calls ScanFolders when single library with empty path but multiple libraries exist", func() {
			putSecondLibrary("Audiobooks", "/audiobooks")

			_, err := startScan("?target=1:")
			Expect(err).ToNot(HaveOccurred())

			Expect(scanFoldersTargets()).To(Equal([]model.ScanTarget{{LibraryID: 1, FolderPath: ""}}))
		})
	})

	DescribeTable("GetScanStatus sends the scan error",
		func(user model.User, expected string) {
			ms.SetLastError("stat /mnt/music: no such file or directory")
			r := httptest.NewRequestWithContext(request.WithUser(ctx, user), http.MethodGet, "/rest/getScanStatus", nil)
			resp, err := api.GetScanStatus(r)
			Expect(err).ToNot(HaveOccurred())
			Expect(resp.ScanStatus.Error).To(Equal(expected))
		},
		Entry("to an admin", model.User{ID: "admin-id", IsAdmin: true}, "stat /mnt/music: no such file or directory"),
		Entry("not to a regular user", model.User{ID: "user-id"}, ""),
	)
})
