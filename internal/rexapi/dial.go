package rexapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"github.com/coder/websocket"
)

// The server ignores the host part, but the rex CLI sends "rex" and a WebSocket URL needs one.
const baseURL = "ws://rex"

func dialWebSocket(ctx context.Context, socketPath string, path string, subprotocol string) (conn *websocket.Conn, err error) {
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _ string, _ string) (c net.Conn, err error) {
				var dialer net.Dialer
				c, err = dialer.DialContext(ctx, "unix", socketPath)
				return
			},
		},
	}
	conn, _, err = websocket.Dial(ctx, baseURL+path, &websocket.DialOptions{
		HTTPClient: client,
		Subprotocols: []string{
			subprotocol,
		},
	})
	if err != nil {
		err = fmt.Errorf("dial %s: %w", path, err)
		return
	}
	if conn.Subprotocol() != subprotocol {
		err = fmt.Errorf("server chose subprotocol %q on %s, want %q", conn.Subprotocol(), path, subprotocol)
		abort(ctx, conn)
		conn = nil
	}
	return
}

// abort drops a connection without the closing handshake.
func abort(ctx context.Context, conn *websocket.Conn) {
	err := conn.CloseNow()
	// The server may have closed the connection already, which is the normal end of a microphone stream.
	if err != nil && !errors.Is(err, net.ErrClosed) {
		slog.DebugContext(ctx, "Close connection", "err", err)
	}
}
