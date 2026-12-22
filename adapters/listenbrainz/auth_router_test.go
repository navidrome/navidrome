package listenbrainz

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("ListenBrainz Auth Router", func() {
	var ctx context.Context

	var sk *fakeSessionKeys
	var httpClient *tests.FakeHttpClient
	var r Router
	var req *http.Request
	var resp *httptest.ResponseRecorder

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		sk = &fakeSessionKeys{KeyName: sessionKeyProperty}
		httpClient = &tests.FakeHttpClient{}
		cl := newClient("http://localhost/", httpClient)
		r = Router{
			sessionKeys: sk,
			client:      cl,
		}
		resp = httptest.NewRecorder()
	})

	Describe("getLinkStatus", func() {
		It("returns false when there is no stored session key", func() {
			req = httptest.NewRequestWithContext(ctx, http.MethodGet, "/listenbrainz/link", nil)
			r.getLinkStatus(resp, req)
			Expect(resp.Code).To(Equal(http.StatusOK))
			var parsed map[string]any
			Expect(json.Unmarshal(resp.Body.Bytes(), &parsed)).To(Succeed())
			Expect(parsed["status"]).To(BeFalse())
		})

		It("returns true when there is a stored session key", func() {
			sk.KeyValue = "sk-1"
			req = httptest.NewRequestWithContext(ctx, http.MethodGet, "/listenbrainz/link", nil)
			r.getLinkStatus(resp, req)
			Expect(resp.Code).To(Equal(http.StatusOK))
			var parsed map[string]any
			Expect(json.Unmarshal(resp.Body.Bytes(), &parsed)).To(Succeed())
			Expect(parsed["status"]).To(BeTrue())
		})
	})

	Describe("link", func() {
		It("returns bad request when no token is sent", func() {
			req = httptest.NewRequestWithContext(ctx, http.MethodPut, "/listenbrainz/link", strings.NewReader(`{}`))
			r.link(resp, req)
			Expect(resp.Code).To(Equal(http.StatusBadRequest))
		})

		It("returns bad request when the token is invalid", func() {
			httpClient.Res = http.Response{
				Body:       io.NopCloser(bytes.NewBufferString(`{"code": 200, "message": "Token invalid.", "valid": false}`)),
				StatusCode: http.StatusOK,
			}

			req = httptest.NewRequestWithContext(ctx, http.MethodPut, "/listenbrainz/link", strings.NewReader(`{"token": "invalid-tok-1"}`))
			r.link(resp, req)
			Expect(resp.Code).To(Equal(http.StatusBadRequest))
		})

		It("saves the session key and returns the username when the token is valid", func() {
			httpClient.Res = http.Response{
				Body:       io.NopCloser(bytes.NewBufferString(`{"code": 200, "message": "Token valid.", "user_name": "ListenBrainzUser", "valid": true}`)),
				StatusCode: http.StatusOK,
			}

			req = httptest.NewRequestWithContext(ctx, http.MethodPut, "/listenbrainz/link", strings.NewReader(`{"token": "tok-1"}`))
			r.link(resp, req)
			Expect(resp.Code).To(Equal(http.StatusOK))
			var parsed map[string]any
			Expect(json.Unmarshal(resp.Body.Bytes(), &parsed)).To(Succeed())
			Expect(parsed["status"]).To(BeTrue())
			Expect(parsed["user"]).To(Equal("ListenBrainzUser"))
			Expect(sk.KeyValue).To(Equal("tok-1"))
		})

		It("rejects a body over the size limit with 413 without reading all of it", func() {
			httpClient.Res = http.Response{
				Body:       io.NopCloser(bytes.NewBufferString(`{"code": 200, "message": "Token valid.", "user_name": "ListenBrainzUser", "valid": true}`)),
				StatusCode: http.StatusOK,
			}
			body := strings.NewReader(`{"token":"` + strings.Repeat("x", 8<<20) + `"}`)
			req = httptest.NewRequestWithContext(ctx, http.MethodPut, "/listenbrainz/link", body)
			r.link(resp, req)
			Expect(body.Len()).To(BeNumerically(">", 0))
			Expect(resp.Code).To(Equal(http.StatusRequestEntityTooLarge))
			Expect(sk.KeyValue).To(BeEmpty())
		})
	})

	Describe("unlink", func() {
		It("removes the session key when unlinking", func() {
			sk.KeyValue = "tok-1"
			req = httptest.NewRequestWithContext(ctx, http.MethodDelete, "/listenbrainz/link", nil)
			r.unlink(resp, req)
			Expect(resp.Code).To(Equal(http.StatusOK))
			Expect(sk.KeyValue).To(Equal(""))
		})
	})
})

type fakeSessionKeys struct {
	KeyName  string
	KeyValue string
}

func (sk *fakeSessionKeys) Put(ctx context.Context, userId, sessionKey string) error {
	sk.KeyValue = sessionKey
	return nil
}

func (sk *fakeSessionKeys) Get(ctx context.Context, userId string) (string, error) {
	return sk.KeyValue, nil
}

func (sk *fakeSessionKeys) Delete(ctx context.Context, userId string) error {
	sk.KeyValue = ""
	return nil
}
