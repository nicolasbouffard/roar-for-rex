// Package appio connects the bridge to the macOS app that runs it as a helper. The app captures the
// microphone itself and sends its samples on standard input, 16 kHz mono signed 16-bit little-endian; the
// bridge reports its state as one JSON object per line on standard output.
package appio

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"

	"github.com/nicolasbouffard/rex-mic-bridge/internal/bridge"
)

// Samples that arrive while no recording reads them are dropped, so the channel only has to absorb the
// moment a recording takes to start reading.
const sessionBuffer = 64

// Event is one line on standard output. The app mirrors State's numbers.
type Event struct {
	State bridge.State `json:"state"`
	Error string       `json:"error,omitempty"`
}

// Reporter writes Events; its Report method is a bridge.StateFunc.
type Reporter struct {
	mu  sync.Mutex
	enc *json.Encoder
}

// StdinRecorder is a bridge.Recorder fed by the app. Each Start hands out the samples that arrive until Close.
type StdinRecorder struct {
	// Done is closed once standard input ends, which means the app is gone.
	Done <-chan struct{}

	done    chan struct{}
	mu      sync.Mutex
	current *session
}

type session struct {
	recorder *StdinRecorder
	chunks   chan []byte
	pending  []byte
	once     sync.Once
}

func NewReporter(ctx context.Context, w io.Writer) (r *Reporter) {
	r = &Reporter{
		enc: json.NewEncoder(w),
	}
	return
}

func (r *Reporter) Report(ctx context.Context, state bridge.State, err error) {
	event := Event{
		State: state,
	}
	if err != nil {
		event.Error = err.Error()
	}
	r.mu.Lock()
	encodeErr := r.enc.Encode(event)
	r.mu.Unlock()
	if encodeErr != nil {
		slog.WarnContext(ctx, "Couldn't report state to the app", "state", state, "err", encodeErr)
	}
}

// NewStdinRecorder reads in until it ends.
func NewStdinRecorder(ctx context.Context, in io.Reader) (r *StdinRecorder) {
	done := make(chan struct{})
	r = &StdinRecorder{
		Done: done,
		done: done,
	}
	go r.readLoop(ctx, in)
	return
}

func (r *StdinRecorder) Start(ctx context.Context) (stream io.ReadCloser, err error) {
	s := &session{
		recorder: r,
		chunks:   make(chan []byte, sessionBuffer),
	}
	r.mu.Lock()
	select {
	case <-r.done:
		err = errors.New("the app stopped sending audio")
	default:
		if r.current != nil {
			r.current.closeLocked()
		}
		r.current = s
		stream = s
	}
	r.mu.Unlock()
	return
}

func (r *StdinRecorder) readLoop(ctx context.Context, in io.Reader) {
	defer func() {
		r.mu.Lock()
		close(r.done)
		if r.current != nil {
			r.current.closeLocked()
		}
		r.mu.Unlock()
	}()
	buf := make([]byte, 4096)
	for {
		n, err := in.Read(buf)
		if n > 0 {
			r.deliver(ctx, append([]byte(nil), buf[:n]...))
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				slog.WarnContext(ctx, "Couldn't read audio from the app", "err", err)
			}
			return
		}
	}
}

func (r *StdinRecorder) deliver(ctx context.Context, chunk []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current == nil {
		return
	}
	select {
	case r.current.chunks <- chunk:
	default:
		slog.DebugContext(ctx, "Drop audio the recording does not read fast enough", "bytes", len(chunk))
	}
}

func (s *session) Read(p []byte) (n int, err error) {
	if len(s.pending) == 0 {
		chunk, ok := <-s.chunks
		if !ok {
			err = io.EOF
			return
		}
		s.pending = chunk
	}
	n = copy(p, s.pending)
	s.pending = s.pending[n:]
	return
}

func (s *session) Close() (err error) {
	s.recorder.mu.Lock()
	if s.recorder.current == s {
		s.recorder.current = nil
	}
	s.closeLocked()
	s.recorder.mu.Unlock()
	return
}

// closeLocked ends the session's reads. The recorder's lock must be held, since deliver sends under it.
func (s *session) closeLocked() {
	s.once.Do(func() {
		close(s.chunks)
	})
}
