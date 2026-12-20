package rexapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	// The server's welcome message announces a 1 MiB message limit; leave room for framing.
	controlReadLimit = 2 << 20
	// Events arrive while requests wait for their response. The buffer has to absorb the bursts that
	// attaching a session produces, because a full buffer stalls the read loop and with it every response.
	eventBuffer  = 1024
	writeTimeout = 10 * time.Second
)

// Control is one rex.control.v1 connection. Call may be used from several goroutines at once.
type Control struct {
	ClientID string
	// Events receives every session event of the sessions this connection is attached to. It is closed
	// once the connection is gone; Err then says why.
	Events <-chan SessionEvent

	conn    *websocket.Conn
	events  chan SessionEvent
	nextID  atomic.Int64
	mu      sync.Mutex
	pending map[string]chan Incoming
	closed  bool
	readErr error
}

func DialControl(ctx context.Context, socketPath string, client ClientInfo) (c *Control, err error) {
	var conn *websocket.Conn
	conn, err = dialWebSocket(ctx, socketPath, "/api/control", ControlSubprotocol)
	if err != nil {
		return
	}
	conn.SetReadLimit(controlReadLimit)
	var welcome Incoming
	welcome, err = handshake(ctx, conn, client)
	if err != nil {
		abort(ctx, conn)
		return
	}
	events := make(chan SessionEvent, eventBuffer)
	c = &Control{
		ClientID: welcome.Client.ID,
		Events:   events,
		conn:     conn,
		events:   events,
		pending:  map[string]chan Incoming{},
	}
	// websocket closes a connection whose read context ends, and cleanup calls still go out after ctx ends:
	// Close ends the read loop instead.
	go c.readLoop(context.WithoutCancel(ctx))
	return
}

// Call sends a request and decodes the response's payload into result, which may be nil.
func (c *Control) Call(ctx context.Context, method string, payload any, result any) (err error) {
	id := "control-" + strconv.FormatInt(c.nextID.Add(1), 10)
	reply := make(chan Incoming, 1)
	c.mu.Lock()
	if c.closed {
		err = fmt.Errorf("connection closed: %w", c.readErr)
		c.mu.Unlock()
		return
	}
	c.pending[id] = reply
	c.mu.Unlock()
	defer c.forget(ctx, id)

	var data []byte
	data, err = json.Marshal(Request{
		Type:    MessageRequest,
		ID:      id,
		Method:  method,
		Payload: payload,
	})
	if err != nil {
		return
	}
	err = c.write(ctx, data)
	if err != nil {
		err = fmt.Errorf("send %s: %w", method, err)
		return
	}
	var msg Incoming
	var ok bool
	select {
	case <-ctx.Done():
		err = ctx.Err()
		return
	case msg, ok = <-reply:
	}
	if !ok {
		err = fmt.Errorf("wait for %s: %w", method, c.Err(ctx))
		return
	}
	if msg.Error != nil {
		err = fmt.Errorf("%s: %w", method, msg.Error)
		return
	}
	if result == nil {
		return
	}
	err = json.Unmarshal(msg.Payload, result)
	if err != nil {
		err = fmt.Errorf("decode %s response: %w", method, err)
	}
	return
}

// Err says why the connection ended. It is only meaningful once Events is closed.
func (c *Control) Err(ctx context.Context) (err error) {
	c.mu.Lock()
	err = c.readErr
	c.mu.Unlock()
	return
}

func (c *Control) Close(ctx context.Context) (err error) {
	err = c.conn.Close(websocket.StatusNormalClosure, "")
	if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
		err = nil
	}
	return
}

// write sends without tying the connection to ctx: websocket closes a connection whose write context ends,
// and a caller giving up on one call must not take the whole connection down.
func (c *Control) write(ctx context.Context, data []byte) (err error) {
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	err = c.conn.Write(ctx, websocket.MessageText, data)
	return
}

func handshake(ctx context.Context, conn *websocket.Conn, client ClientInfo) (welcome Incoming, err error) {
	var data []byte
	data, err = json.Marshal(Hello{
		Type:        MessageHello,
		Client:      client,
		APIRevision: APIRevision,
	})
	if err != nil {
		return
	}
	err = conn.Write(ctx, websocket.MessageText, data)
	if err != nil {
		err = fmt.Errorf("send hello: %w", err)
		return
	}
	_, data, err = conn.Read(ctx)
	if err != nil {
		err = fmt.Errorf("read welcome: %w", err)
		return
	}
	err = json.Unmarshal(data, &welcome)
	if err != nil {
		err = fmt.Errorf("decode welcome: %w", err)
		return
	}
	if welcome.Type != MessageWelcome || welcome.Client == nil {
		err = fmt.Errorf("expected a welcome, got %s", data)
		return
	}
	if welcome.APIRevision < MinAPIRevision {
		err = fmt.Errorf("the Rex server speaks API revision %d, Rex Microphone needs %d or later: update Rex on that machine", welcome.APIRevision, MinAPIRevision)
	}
	return
}

func (c *Control) readLoop(ctx context.Context) {
	var err error
	defer func() {
		c.mu.Lock()
		c.readErr = err
		c.closed = true
		for id, reply := range c.pending {
			close(reply)
			delete(c.pending, id)
		}
		c.mu.Unlock()
		close(c.events)
	}()
	for {
		var data []byte
		_, data, err = c.conn.Read(ctx)
		if err != nil {
			err = fmt.Errorf("read control stream: %w", err)
			return
		}
		var msg Incoming
		err = json.Unmarshal(data, &msg)
		if err != nil {
			err = fmt.Errorf("decode control message: %w", err)
			return
		}
		switch msg.Type {
		case MessageResponse:
			c.deliver(ctx, msg)
		case MessageEvent:
			c.dispatchEvent(ctx, msg)
		default:
			slog.DebugContext(ctx, "Ignore control message", "type", msg.Type)
		}
	}
}

func (c *Control) deliver(ctx context.Context, msg Incoming) {
	c.mu.Lock()
	reply, ok := c.pending[msg.ID]
	delete(c.pending, msg.ID)
	c.mu.Unlock()
	if !ok {
		slog.DebugContext(ctx, "Ignore response nobody waits for", "id", msg.ID)
		return
	}
	reply <- msg
}

func (c *Control) dispatchEvent(ctx context.Context, msg Incoming) {
	var outer Event
	err := json.Unmarshal(msg.Payload, &outer)
	if err != nil {
		slog.WarnContext(ctx, "Couldn't decode event", "err", err)
		return
	}
	if outer.Type != EventSession {
		return
	}
	var event SessionEvent
	err = json.Unmarshal(outer.Payload, &event)
	if err != nil {
		slog.WarnContext(ctx, "Couldn't decode session event", "err", err)
		return
	}
	c.events <- event
}

func (c *Control) forget(ctx context.Context, id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}
