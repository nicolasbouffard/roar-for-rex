package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicolasbouffard/roar-for-rex/internal/rexapi"
)

const waitFor = 3 * time.Second

// fakeRex plays the parts of a Rex server that the bridge uses, over a Unix socket.
type fakeRex struct {
	t          *testing.T
	socketPath string

	mu      sync.Mutex
	methods []string
	control *websocket.Conn
	// sessionsMissing is how many more times target.resolve finds no session.
	sessionsMissing int

	ticketFrames chan []byte
	audio        chan []byte
	halfClosed   chan struct{}
	header       chan struct{}
}

type staticEndpoint struct {
	socketPath string
}

// fakeRecorder hands each recording's write end to the test, which plays the microphone.
type fakeRecorder struct {
	started chan *io.PipeWriter
}

func TestRecordsOnlyWhileAProgramListens(t *testing.T) {
	rex := newFakeRex(t, true)
	rec := &fakeRecorder{
		started: make(chan *io.PipeWriter, 1),
	}
	stop := runBridge(t, rex, rec, 0)

	waitForMethod(t, rex, rexapi.MethodBlockMethod)
	assertNoRecording(t, rec)

	rex.sendStatus(t, true)
	mic := receive(t, rec.started)
	// The pump reads this before the stream is open, so it must never reach the server.
	_, err := mic.Write(bytes.Repeat([]byte{
		0xaa,
	}, chunkBytes))
	require.NoError(t, err)
	close(rex.header)
	assert.Equal(t, []byte{
		0x01,
		0x00,
		0x01,
		0x02,
		0x03,
		0x04,
		0x05,
		0x06,
		0x07,
		0x08,
		0x09,
		0x0a,
		0x0b,
		0x0c,
		0x0d,
		0x0e,
		0x0f,
	}, receive(t, rex.ticketFrames))
	speech := bytes.Repeat([]byte{
		0x2a,
	}, chunkBytes)
	go speak(mic, speech)
	assert.Equal(t, speech, receive(t, rex.audio))
	assert.Equal(t, speech, receive(t, rex.audio))

	rex.sendStatus(t, false)
	receive(t, rex.halfClosed)

	stop()
	assert.Equal(t, []string{
		"target.resolve",
		"session.attach",
		"session.list_blocks",
		"session.new_block",
		"session.own_block",
		"block.method",
		"data.connect",
		"session.disown_block",
	}, rex.calledMethods())
}

func TestTimeLimitHoldsTheMicrophoneOffUntilTheProgramStops(t *testing.T) {
	rex := newFakeRex(t, false)
	rec := &fakeRecorder{
		started: make(chan *io.PipeWriter, 1),
	}
	stop := runBridge(t, rex, rec, 200*time.Millisecond)
	defer stop()
	waitForMethod(t, rex, rexapi.MethodBlockMethod)

	rex.sendStatus(t, true)
	receive(t, rex.ticketFrames)
	receive(t, rec.started)
	receive(t, rex.halfClosed)
	assertNoRecording(t, rec)

	rex.sendStatus(t, false)
	rex.sendStatus(t, true)
	receive(t, rex.ticketFrames)
	receive(t, rec.started)
}

// newFakeRex starts a fake server. With holdHeader, data streams wait for the test to close rex.header
// before the server accepts audio.
func TestReportsWhenRexMicrophoneIsNotReady(t *testing.T) {
	rex := newFakeRex(t, false)
	rec := &fakeRecorder{
		started: make(chan *io.PipeWriter, 1),
	}
	type change struct {
		state State
		err   string
	}
	changes := make(chan change, 16)
	stop := runBridgeWithStates(t, rex, rec, 0, func(ctx context.Context, state State, err error) {
		c := change{
			state: state,
		}
		if err != nil {
			c.err = err.Error()
		}
		changes <- c
	})
	defer stop()

	assert.Equal(t, change{
		state: StateConnecting,
	}, receive(t, changes))
	assert.Equal(t, change{
		state: StateWaiting,
	}, receive(t, changes))
	rex.sendStatusPayload(t, map[string]any{
		"flavor":    "microphone",
		"ready":     false,
		"listening": false,
		"problems": []any{
			map[string]any{
				"code":    "not_console_user",
				"message": "Log in at the Mac.",
			},
		},
	})
	assert.Equal(t, change{
		state: StateNotReady,
		err:   "Log in at the Mac.",
	}, receive(t, changes))
	rex.sendStatus(t, false)
	assert.Equal(t, change{
		state: StateWaiting,
	}, receive(t, changes))
}

func TestWaitsForASessionOnTheSameConnection(t *testing.T) {
	rex := newFakeRex(t, false)
	rex.sessionsMissing = 1
	rec := &fakeRecorder{
		started: make(chan *io.PipeWriter, 1),
	}
	states := make(chan State, 16)
	stop := runBridgeWithStates(t, rex, rec, 0, func(ctx context.Context, state State, err error) {
		states <- state
	})
	defer stop()

	assert.Equal(t, StateConnecting, receive(t, states))
	assert.Equal(t, StateNoSession, receive(t, states))
	assert.Equal(t, StateWaiting, receive(t, states))
	assert.Equal(t, []string{
		"target.resolve",
		"target.resolve",
		"session.attach",
		"session.list_blocks",
		"session.new_block",
		"session.own_block",
		"block.method",
	}, rex.calledMethods())
}

func newFakeRex(t *testing.T, holdHeader bool) (rex *fakeRex) {
	// t.TempDir is too deep for the 104-byte limit on Unix socket paths on macOS.
	dir, err := os.MkdirTemp("", "rfr")
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, os.RemoveAll(dir))
	})
	rex = &fakeRex{
		t:            t,
		socketPath:   filepath.Join(dir, "rex.sock"),
		ticketFrames: make(chan []byte, 4),
		audio:        make(chan []byte, 16),
		halfClosed:   make(chan struct{}, 4),
		header:       make(chan struct{}),
	}
	if !holdHeader {
		close(rex.header)
	}
	listener, err := net.Listen("unix", rex.socketPath)
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/control", rex.serveControl)
	mux.HandleFunc("/api/data", rex.serveData)
	server := httptest.NewUnstartedServer(mux)
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	return
}

func runBridge(t *testing.T, rex *fakeRex, rec *fakeRecorder, maxDuration time.Duration) (stop func()) {
	stop = runBridgeWithStates(t, rex, rec, maxDuration, nil)
	return
}

func runBridgeWithStates(t *testing.T, rex *fakeRex, rec *fakeRecorder, maxDuration time.Duration, onState StateFunc) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Endpoint: &staticEndpoint{
				socketPath: rex.socketPath,
			},
			Recorder:    rec,
			MaxDuration: maxDuration,
			OnState:     onState,
			Client: rexapi.ClientInfo{
				Kind:     "cli",
				Platform: "darwin",
				Name:     "roar-for-rex",
				Version:  "test",
			},
		})
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			require.NoError(t, receive(t, done))
		})
	}
	t.Cleanup(stop)
	return
}

func (r *fakeRex) serveControl(w http.ResponseWriter, req *http.Request) {
	conn, err := websocket.Accept(w, req, &websocket.AcceptOptions{
		Subprotocols: []string{
			rexapi.ControlSubprotocol,
		},
	})
	if err != nil {
		return
	}
	ctx := req.Context()
	_, _, err = conn.Read(ctx)
	if err != nil {
		return
	}
	r.mu.Lock()
	r.control = conn
	r.mu.Unlock()
	r.write(ctx, conn, map[string]any{
		"type": "welcome",
		"client": map[string]any{
			"id": "client:bridge",
		},
		"api_revision": 57,
	})
	for {
		var data []byte
		_, data, err = conn.Read(ctx)
		if err != nil {
			return
		}
		var request struct {
			ID     string `json:"id"`
			Method string `json:"method"`
		}
		if json.Unmarshal(data, &request) != nil {
			return
		}
		r.mu.Lock()
		r.methods = append(r.methods, request.Method)
		payload := r.answer(request.Method)
		if request.Method == rexapi.MethodTargetResolve && r.sessionsMissing > 0 {
			r.sessionsMissing--
			payload = map[string]any{
				"results": []any{
					map[string]any{
						"query":  "",
						"status": "not_found",
					},
				},
			}
		}
		r.mu.Unlock()
		r.write(ctx, conn, map[string]any{
			"type":    "response",
			"id":      request.ID,
			"payload": payload,
		})
	}
}

func (r *fakeRex) answer(method string) (payload any) {
	switch method {
	case rexapi.MethodTargetResolve:
		payload = map[string]any{
			"results": []any{
				map[string]any{
					"query":  "",
					"status": "resolved",
					"target": map[string]any{
						"kind":       "session",
						"session_id": "session:s1",
					},
				},
			},
		}
	case rexapi.MethodListBlocks:
		payload = map[string]any{
			"blocks": []any{},
		}
	case rexapi.MethodNewBlock:
		payload = map[string]any{
			"block_id": "block:mic",
		}
	case rexapi.MethodBlockMethod:
		payload = map[string]any{
			"flavor":    "microphone",
			"ready":     true,
			"listening": false,
		}
	case rexapi.MethodDataConnect:
		payload = map[string]any{
			"ticket":        "AAECAwQFBgcICQoLDA0ODw",
			"expires_in_ms": 60000,
		}
	default:
		payload = map[string]any{}
	}
	return
}

func (r *fakeRex) serveData(w http.ResponseWriter, req *http.Request) {
	conn, err := websocket.Accept(w, req, &websocket.AcceptOptions{
		Subprotocols: []string{
			rexapi.MicrophoneSubprotocol,
		},
	})
	if err != nil {
		return
	}
	ctx := req.Context()
	var ticket []byte
	_, ticket, err = conn.Read(ctx)
	if err != nil {
		return
	}
	r.ticketFrames <- ticket
	<-r.header
	err = conn.Write(ctx, websocket.MessageBinary, make([]byte, 32))
	if err != nil {
		return
	}
	for {
		var frame []byte
		_, frame, err = conn.Read(ctx)
		if err != nil {
			return
		}
		if len(frame) == 0 {
			r.halfClosed <- struct{}{}
			err = conn.Close(websocket.StatusNormalClosure, "")
			if err != nil {
				r.t.Log("fake Rex close:", err)
			}
			return
		}
		// The test reads only the first frames; dropping the rest keeps the stream flowing.
		select {
		case r.audio <- frame:
		default:
		}
	}
}

func (r *fakeRex) sendStatus(t *testing.T, listening bool) {
	r.sendStatusPayload(t, map[string]any{
		"flavor":    "microphone",
		"ready":     true,
		"listening": listening,
	})
}

func (r *fakeRex) sendStatusPayload(t *testing.T, status map[string]any) {
	r.mu.Lock()
	conn := r.control
	r.mu.Unlock()
	r.write(context.Background(), conn, map[string]any{
		"type": "event",
		"seq":  1,
		"payload": map[string]any{
			"type": "session_event",
			"payload": map[string]any{
				"session_id": "session:s1",
				"event": map[string]any{
					"type": "block_event",
					"payload": map[string]any{
						"block_id":     "block:mic",
						"creator_name": "com.superlogical.audio",
						"name":         "status_changed",
						"payload":      status,
					},
				},
			},
		},
	})
}

func (r *fakeRex) write(ctx context.Context, conn *websocket.Conn, message any) {
	data, err := json.Marshal(message)
	require.NoError(r.t, err)
	err = conn.Write(ctx, websocket.MessageText, data)
	if err != nil {
		r.t.Log("fake Rex write:", err)
	}
}

func (r *fakeRex) calledMethods() (methods []string) {
	r.mu.Lock()
	methods = append(methods, r.methods...)
	r.mu.Unlock()
	return
}

func (e *staticEndpoint) Open(ctx context.Context) (socketPath string, err error) {
	socketPath = e.socketPath
	return
}

func (e *staticEndpoint) Close(ctx context.Context) (err error) {
	return
}

func (f *fakeRecorder) Start(ctx context.Context) (stream io.ReadCloser, err error) {
	reader, writer := io.Pipe()
	f.started <- writer
	stream = reader
	return
}

// speak plays the microphone, one chunk every 20 ms, until the recording ends.
func speak(mic *io.PipeWriter, chunk []byte) {
	for {
		_, err := mic.Write(chunk)
		if err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitForMethod(t *testing.T, rex *fakeRex, method string) {
	require.Eventually(t, func() (called bool) {
		for _, m := range rex.calledMethods() {
			if m == method {
				called = true
			}
		}
		return
	}, waitFor, 10*time.Millisecond)
}

func assertNoRecording(t *testing.T, rec *fakeRecorder) {
	select {
	case <-rec.started:
		t.Fatal("the microphone turned on")
	case <-time.After(300 * time.Millisecond):
	}
}

func receive[T any](t *testing.T, ch <-chan T) (value T) {
	t.Helper()
	select {
	case value = <-ch:
	case <-time.After(waitFor):
		t.Fatal("nothing arrived in time")
	}
	return
}
