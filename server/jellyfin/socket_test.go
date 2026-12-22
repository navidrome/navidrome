package jellyfin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/persistence"

	"github.com/gorilla/websocket"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("handleSocket", func() {
	var ctx context.Context

	var api *Router

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = &Router{}
	})

	// Jellyfin's real-time clients (e.g. Finamp) open a WebSocket right after login; without
	// a working handshake here they 404-loop-reconnect instead of settling into a session.
	It("upgrades the connection and sends ForceKeepAlive", func() {
		srv := httptest.NewServer(http.HandlerFunc(api.handleSocket))
		defer srv.Close()

		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
		conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
		Expect(err).ToNot(HaveOccurred())
		defer conn.Close()

		Expect(conn.SetReadDeadline(time.Now().Add(2 * time.Second))).To(Succeed())
		var msg map[string]any
		Expect(conn.ReadJSON(&msg)).To(Succeed())
		Expect(msg["MessageType"]).To(Equal("ForceKeepAlive"))
		Expect(msg["Data"]).To(BeNumerically("==", 60))
	})

	It("replies to a KeepAlive message with a KeepAlive of its own", func() {
		srv := httptest.NewServer(http.HandlerFunc(api.handleSocket))
		defer srv.Close()

		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
		conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
		Expect(err).ToNot(HaveOccurred())
		defer conn.Close()

		Expect(conn.SetReadDeadline(time.Now().Add(2 * time.Second))).To(Succeed())
		var handshake map[string]any
		Expect(conn.ReadJSON(&handshake)).To(Succeed())
		Expect(handshake["MessageType"]).To(Equal("ForceKeepAlive"))

		Expect(conn.WriteJSON(map[string]any{"MessageType": "KeepAlive"})).To(Succeed())

		Expect(conn.SetReadDeadline(time.Now().Add(2 * time.Second))).To(Succeed())
		var reply map[string]any
		Expect(conn.ReadJSON(&reply)).To(Succeed())
		Expect(reply["MessageType"]).To(Equal("KeepAlive"))
	})

	Context("message size", func() {
		var conn *websocket.Conn

		BeforeEach(func() {
			srv := httptest.NewServer(http.HandlerFunc(api.handleSocket))
			DeferCleanup(srv.Close)

			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
			var err error
			conn, _, err = websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(conn.Close)

			Expect(conn.SetReadDeadline(time.Now().Add(2 * time.Second))).To(Succeed())
			var handshake map[string]any
			Expect(conn.ReadJSON(&handshake)).To(Succeed())
		})

		const paddedPrefix = `{"MessageType":"KeepAlive","Pad":"`

		// keepAliveWithPadding builds a KeepAlive message whose JSON encoding is exactly size bytes.
		keepAliveWithPadding := func(size int) []byte {
			const suffix = `"}`
			return []byte(paddedPrefix + strings.Repeat("a", size-len(paddedPrefix)-len(suffix)) + suffix)
		}

		It("still answers a KeepAlive exactly at the limit", func() {
			Expect(conn.WriteMessage(websocket.TextMessage, keepAliveWithPadding(socketMaxMessageSize))).To(Succeed())

			Expect(conn.SetReadDeadline(time.Now().Add(2 * time.Second))).To(Succeed())
			var reply map[string]any
			Expect(conn.ReadJSON(&reply)).To(Succeed())
			Expect(reply["MessageType"]).To(Equal("KeepAlive"))
		})

		// expectClosedByServer accepts any read error but a timeout: closing with unread data can
		// surface as a TCP reset instead of the "message too big" close frame.
		expectClosedByServer := func() {
			Expect(conn.SetReadDeadline(time.Now().Add(2 * time.Second))).To(Succeed())
			_, data, err := conn.ReadMessage()
			Expect(err).To(HaveOccurred(), "server replied instead of closing: %s", data)
			Expect(os.IsTimeout(err)).To(BeFalse(), "server did not close the connection: %v", err)
		}

		It("closes the connection when a message is over the limit", func() {
			_ = conn.WriteMessage(websocket.TextMessage, keepAliveWithPadding(socketMaxMessageSize+1))
			expectClosedByServer()
		})

		// The final frame is never sent, so a server that buffers the whole message times out instead.
		It("closes the connection before the oversized message is complete", func() {
			w, err := conn.NextWriter(websocket.TextMessage)
			Expect(err).ToNot(HaveOccurred())
			_, err = w.Write([]byte(paddedPrefix))
			Expect(err).ToNot(HaveOccurred())
			// Write errors are expected once the server closes the connection.
			chunk := []byte(strings.Repeat("a", 4096))
			for range 2 * socketMaxMessageSize / len(chunk) {
				if _, err := w.Write(chunk); err != nil {
					break
				}
			}

			expectClosedByServer()
		})
	})

	It("closes the connection when the client disconnects, without leaving the handler hanging", func() {
		srv := httptest.NewServer(http.HandlerFunc(api.handleSocket))
		defer srv.Close()

		wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
		conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
		Expect(err).ToNot(HaveOccurred())

		Expect(conn.SetReadDeadline(time.Now().Add(2 * time.Second))).To(Succeed())
		var handshake map[string]any
		Expect(conn.ReadJSON(&handshake)).To(Succeed())

		Expect(conn.Close()).To(Succeed())
	})

	// End-to-end: proves /socket is reachable through the full router (case-insensitive
	// wrapper + chi mux + auth middleware) with a real network listener, exactly as Finamp
	// hits it in production with ?api_key=<jwt>.
	Context("mounted behind the full router and auth middleware", func() {
		var ds model.DataStore
		var token string

		BeforeEach(func() {
			ds = persistence.New(db.Db())
			auth.Init(ctx, ds)
			Expect(ds.User().Put(GinkgoT().Context(), &model.User{ID: testID("u1"), UserName: "alice", NewPassword: "secret"})).To(Succeed())

			t, err := auth.CreateToken(&model.User{ID: testID("u1"), UserName: "alice"})
			Expect(err).ToNot(HaveOccurred())
			token = t

			api = New(ds, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
		})

		It("upgrades when authenticated via the api_key query parameter", func() {
			srv := httptest.NewServer(api)
			defer srv.Close()

			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/socket?api_key=" + token
			conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
			Expect(err).ToNot(HaveOccurred())
			defer conn.Close()

			Expect(conn.SetReadDeadline(time.Now().Add(2 * time.Second))).To(Succeed())
			var msg map[string]any
			Expect(conn.ReadJSON(&msg)).To(Succeed())
			Expect(msg["MessageType"]).To(Equal("ForceKeepAlive"))
		})

		It("rejects the upgrade with no api_key", func() {
			srv := httptest.NewServer(api)
			defer srv.Close()

			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/socket"
			_, resp, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
			Expect(err).To(HaveOccurred())
			Expect(resp.StatusCode).To(Equal(http.StatusUnauthorized))
		})
	})
})
