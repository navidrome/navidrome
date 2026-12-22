package jellyfin

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
)

// socketKeepAliveInterval (seconds) is sent in the initial ForceKeepAlive, for the client to time its
// KeepAlive messages.
const socketKeepAliveInterval = 60

// socketReadTimeout is generous relative to socketKeepAliveInterval so a single delayed
// KeepAlive doesn't drop the connection.
const socketReadTimeout = 90 * time.Second

// socketMaxMessageSize bounds what ReadJSON buffers per message. Clients only send KeepAlive and
// *Start/*Stop subscription messages, all well under 1 KiB.
const socketMaxMessageSize = 64 * 1024

var socketUpgrader = websocket.Upgrader{
	// Any origin is safe: the request is authenticated by a token it carries explicitly, never by a
	// cookie that another site could make the browser send.
	CheckOrigin: func(*http.Request) bool { return true },
}

// handleSocket implements Jellyfin's /socket WebSocket endpoint. Finamp opens it right after login
// and 404-loop-reconnects without it. Minimal: keeps the connection alive and answers KeepAlive
// pings, with no session/playstate push.
func (api *Router) handleSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := socketUpgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.WarnContext(r.Context(), "Jellyfin API: WebSocket upgrade failed", "error", err)
		return
	}
	defer conn.Close()
	conn.SetReadLimit(socketMaxMessageSize)

	if err := conn.WriteJSON(map[string]any{"MessageType": "ForceKeepAlive", "Data": socketKeepAliveInterval}); err != nil {
		slog.WarnContext(r.Context(), "Jellyfin API: WebSocket failed to send ForceKeepAlive", "error", err)
		return
	}

	for {
		_ = conn.SetReadDeadline(time.Now().Add(socketReadTimeout))
		var msg struct {
			MessageType string `json:"MessageType"`
		}
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}
		if msg.MessageType == "KeepAlive" {
			if err := conn.WriteJSON(map[string]any{"MessageType": "KeepAlive"}); err != nil {
				return
			}
		}
	}
}
