package nativeapi

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/server"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// countingReader records how many bytes the handler read from the request body.
type countingReader struct {
	r    io.Reader
	read int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += int64(n)
	return n, err
}

const oversizedBody = 8 << 20

// expectOversizedRejected sends an oversizedBody-byte JSON body as user and expects a 413 without it being read in full.
func expectOversizedRejected(router http.Handler, user model.User, method, path string) {
	GinkgoHelper()
	token, err := auth.CreateToken(&user)
	Expect(err).ToNot(HaveOccurred())
	prefix := `{"name":"`
	body := &countingReader{r: io.MultiReader(strings.NewReader(prefix), bytes.NewReader(bytes.Repeat([]byte("x"), oversizedBody-len(prefix))))}
	req := httptest.NewRequestWithContext(GinkgoT().Context(), method, path, body)
	req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	Expect(body.read).To(BeNumerically("<", oversizedBody))
	Expect(w.Code).To(Equal(http.StatusRequestEntityTooLarge))
}

var _ = Describe("REST resource endpoints", func() {
	var (
		ctx    context.Context
		router http.Handler
		user   = model.User{ID: "user-1", UserName: "regular", IsAdmin: false, NewPassword: "pass"}
	)

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		conf.Update(func(c *conf.Options) {
			c.EnableSharing = false
			c.SessionTimeout = time.Minute
		})
		ds := persistence.New(db.Db())
		auth.Init(ctx, ds)
		putUsers(ctx, ds, &user)
		router = server.JWTVerifier(newTestRouter(ds, nil, nil, nil))
	})

	DescribeTable("rejects a body over the size limit with 413 without reading all of it",
		func(method, path string) {
			expectOversizedRejected(router, user, method, path)
		},
		Entry("POST /player", http.MethodPost, "/player"),
		Entry("PUT /player/{id}", http.MethodPut, "/player/p-1"),
		Entry("PUT /user/{id}", http.MethodPut, "/user/user-1"),
	)
})
