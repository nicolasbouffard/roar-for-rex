package rexapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	// A data stream opens with one binary message: this byte, then the ticket's 16 raw bytes. That is what the
	// rex CLI sends; the server rejects the stream otherwise.
	ticketFrameKind byte = 0x01
	ticketBytes          = 16
	// How long Finish waits for the server to close the stream after the half-close.
	finishWait = 3 * time.Second
)

// MicrophoneStream carries 16 kHz mono s16le samples to a microphone block.
type MicrophoneStream struct {
	// Closed is closed once the server ended the stream; Err then says why.
	Closed <-chan struct{}

	conn     *websocket.Conn
	closed   chan struct{}
	mu       sync.Mutex
	closeErr error
}

// OpenMicrophoneStream opens the data stream that a data.connect ticket grants and waits until the server takes it.
func OpenMicrophoneStream(ctx context.Context, socketPath string, ticket string) (s *MicrophoneStream, err error) {
	var frame []byte
	frame, err = encodeTicketFrame(ctx, ticket)
	if err != nil {
		return
	}
	var conn *websocket.Conn
	conn, err = dialWebSocket(ctx, socketPath, "/api/data", MicrophoneSubprotocol)
	if err != nil {
		return
	}
	err = conn.Write(ctx, websocket.MessageBinary, frame)
	if err != nil {
		err = fmt.Errorf("send ticket: %w", err)
		abort(ctx, conn)
		return
	}
	// The server answers the ticket with one binary message before it accepts audio. Its content (a stream
	// header) is not needed here, only the fact that the stream is open.
	_, _, err = conn.Read(ctx)
	if err != nil {
		err = fmt.Errorf("read stream header: %w", err)
		abort(ctx, conn)
		return
	}
	closed := make(chan struct{})
	s = &MicrophoneStream{
		Closed: closed,
		conn:   conn,
		closed: closed,
	}
	// websocket closes a connection whose read context ends, and the stream must outlive ctx long enough for
	// Finish to half-close it.
	go s.readLoop(context.WithoutCancel(ctx))
	return
}

// Write sends samples. websocket closes the stream if ctx ends during the write.
func (s *MicrophoneStream) Write(ctx context.Context, samples []byte) (err error) {
	err = s.conn.Write(ctx, websocket.MessageBinary, samples)
	return
}

// Finish half-closes the stream, which tells the block that the microphone turned off, then waits for the
// server to close it.
func (s *MicrophoneStream) Finish(ctx context.Context) (err error) {
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(ctx, finishWait)
	defer cancel()
	defer abort(ctx, s.conn)
	err = s.conn.Write(ctx, websocket.MessageBinary, nil)
	if err != nil {
		err = fmt.Errorf("send half-close: %w", err)
		return
	}
	select {
	case <-s.closed:
		err = s.Err(ctx)
	case <-ctx.Done():
		err = errors.New("server did not close the stream after the half-close")
	}
	return
}

// Err says why the server ended the stream. It is nil for a normal close.
func (s *MicrophoneStream) Err(ctx context.Context) (err error) {
	s.mu.Lock()
	err = s.closeErr
	s.mu.Unlock()
	return
}

func encodeTicketFrame(ctx context.Context, ticket string) (frame []byte, err error) {
	var raw []byte
	raw, err = base64.RawURLEncoding.DecodeString(ticket)
	if err != nil {
		err = fmt.Errorf("decode ticket %q: %w", ticket, err)
		return
	}
	if len(raw) != ticketBytes {
		err = fmt.Errorf("ticket %q has %d bytes, want %d", ticket, len(raw), ticketBytes)
		return
	}
	frame = append([]byte{ticketFrameKind}, raw...)
	return
}

func (s *MicrophoneStream) readLoop(ctx context.Context) {
	var err error
	defer func() {
		if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
			err = nil
		}
		s.mu.Lock()
		s.closeErr = err
		s.mu.Unlock()
		close(s.closed)
	}()
	for {
		_, _, err = s.conn.Read(ctx)
		if err != nil {
			err = fmt.Errorf("read microphone stream: %w", err)
			return
		}
		slog.DebugContext(ctx, "Ignore message on microphone stream")
	}
}
