// Package bridge turns this Mac's microphone on while a program on the remote Rex server records from Rex
// Microphone, and streams it there.
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/nicolasbouffard/roar-for-rex/internal/rexapi"
)

const (
	// 20 ms of 16 kHz mono s16le, the chunk size the rex CLI sends.
	chunkBytes     = 640
	bytesPerSecond = 32000
	minBackoff     = 2 * time.Second
	maxBackoff     = 30 * time.Second
	// The run's context is already cancelled when cleanup calls go out, so they get their own deadline.
	cleanupTimeout = 3 * time.Second
	writeTimeout   = 5 * time.Second
	// How often to look again for a Rex session while the remote Mac has none.
	sessionPoll     = 2 * time.Second
	microphoneLabel = "microphone"
	resolvedStatus  = "resolved"
)

// State is what the bridge is doing, for a user interface. Its values cross to the macOS app as numbers:
// append new ones, never renumber.
type State int

const (
	StateUnknown State = iota
	StateConnecting
	// StateWaiting: connected, the microphone is off until a program on the remote Mac records.
	StateWaiting
	StateRecording
	// StateDisconnected comes with the error that ended the connection; a new attempt follows.
	StateDisconnected
	// StateNotReady: connected, but Rex Microphone cannot play audio on the remote Mac; the error says why.
	StateNotReady
	// StateNoSession: connected, but the remote Rex server has no session to hold the microphone block yet.
	StateNoSession
)

// stopReason says why a recording ended.
type stopReason int

const (
	stopUnknown stopReason = iota
	stopListenerGone
	stopMaxDuration
	stopServerClosed
	stopRecorderEnded
	stopShutdown
	stopSetupFailed
)

// Endpoint gives the path of a Unix socket that leads to the Rex server, such as an SSH tunnel's.
type Endpoint interface {
	Open(ctx context.Context) (socketPath string, err error)
	Close(ctx context.Context) (err error)
}

// Recorder turns this Mac's microphone on; closing the stream turns it off. The stream carries 16 kHz mono
// signed 16-bit little-endian samples.
type Recorder interface {
	Start(ctx context.Context) (stream io.ReadCloser, err error)
}

// StateFunc hears about every change of State. err is only set with StateDisconnected and StateNotReady.
type StateFunc func(ctx context.Context, state State, err error)

type Options struct {
	Endpoint Endpoint
	Recorder Recorder
	// Session picks the Rex session that holds the microphone block, as a label or ID; empty means the
	// server's default session. Rex Microphone is one device for the whole machine, whichever session it is.
	Session string
	// MaxDuration ends a recording that runs longer; zero means no limit.
	MaxDuration time.Duration
	Client      rexapi.ClientInfo
	// OnState may be nil.
	OnState StateFunc
}

// session is one connection's state. Only the goroutine running loop touches it.
type session struct {
	opts       Options
	control    *rexapi.Control
	socketPath string
	sessionID  string
	blockID    string
	// owned saves a round trip before each recording: only a block's owner may stream into it.
	owned     bool
	listening bool
	// notReady holds what keeps Rex Microphone from working, as last reported; empty when it is ready.
	notReady string
	// holding stops a new recording from starting until no program listens any more, after one ended for
	// another reason than the listener leaving: the time limit, or another client taking the microphone.
	holding bool
	current *recording
}

type recording struct {
	cancel context.CancelCauseFunc
	done   chan recordingResult
}

type recordingResult struct {
	reason stopReason
	sent   int64
	err    error
}

type pumpResult struct {
	sent int64
	err  error
}

var (
	errListenerGone = errors.New("no program records from Rex Microphone any more")
	errShutdown     = errors.New("roar-for-rex is stopping")
)

// Run keeps a connection to the Rex server and serves its microphone until ctx ends, reconnecting after failures.
func Run(ctx context.Context, opts Options) (err error) {
	backoff := minBackoff
	for {
		started := time.Now()
		report(ctx, opts, StateConnecting, nil)
		err = runOnce(ctx, opts)
		if ctx.Err() != nil {
			err = nil
			return
		}
		report(ctx, opts, StateDisconnected, err)
		if time.Since(started) > maxBackoff {
			backoff = minBackoff
		}
		slog.WarnContext(ctx, "Couldn't stay connected to Rex, retrying", "retry_in", backoff, "err", err)
		select {
		case <-ctx.Done():
			err = nil
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func runOnce(ctx context.Context, opts Options) (err error) {
	var socketPath string
	socketPath, err = opts.Endpoint.Open(ctx)
	if err != nil {
		err = fmt.Errorf("open endpoint: %w", err)
		return
	}
	defer func() {
		closeErr := opts.Endpoint.Close(context.WithoutCancel(ctx))
		if closeErr != nil {
			slog.WarnContext(ctx, "Couldn't close endpoint", "err", closeErr)
		}
	}()
	var control *rexapi.Control
	control, err = rexapi.DialControl(ctx, socketPath, opts.Client)
	if err != nil {
		err = fmt.Errorf("dial control: %w", err)
		return
	}
	defer func() {
		closeErr := control.Close(context.WithoutCancel(ctx))
		if closeErr != nil {
			slog.DebugContext(ctx, "Close control connection", "err", closeErr)
		}
	}()
	s := &session{
		opts:       opts,
		control:    control,
		socketPath: socketPath,
	}
	var status rexapi.MicrophoneStatus
	status, err = s.setup(ctx)
	if err != nil {
		return
	}
	defer s.disown(ctx)
	slog.InfoContext(ctx, "Connected to Rex Microphone, waiting for a program to record", "session", s.sessionID, "block", s.blockID, "device", status.Device)
	report(ctx, opts, StateWaiting, nil)
	err = s.loop(ctx, status)
	return
}

func (s *session) setup(ctx context.Context) (status rexapi.MicrophoneStatus, err error) {
	s.sessionID, err = s.waitForSession(ctx)
	if err != nil {
		return
	}
	err = s.control.Call(ctx, rexapi.MethodSessionAttach, rexapi.SessionRequest{
		SessionID: s.sessionID,
	}, nil)
	if err != nil {
		return
	}
	s.blockID, err = s.findOrCreateMicrophone(ctx)
	if err != nil {
		return
	}
	err = s.take(ctx)
	if err != nil {
		return
	}
	s.owned = true
	err = s.control.Call(ctx, rexapi.MethodBlockMethod, rexapi.BlockMethodRequest{
		SessionID: s.sessionID,
		BlockID:   s.blockID,
		Method:    rexapi.BlockStatusMethod,
	}, &status)
	return
}

// waitForSession resolves the Rex session to hold the microphone block. The remote Mac may have none yet, for
// example right after it started: then this asks again, on the same connection, until one appears.
func (s *session) waitForSession(ctx context.Context) (sessionID string, err error) {
	waiting := false
	for {
		var resolved rexapi.TargetResolveResponse
		err = s.control.Call(ctx, rexapi.MethodTargetResolve, rexapi.TargetResolveRequest{
			Kinds: []rexapi.TargetKind{
				rexapi.TargetSession,
			},
			Queries: []string{
				s.opts.Session,
			},
		}, &resolved)
		if err != nil {
			return
		}
		if len(resolved.Results) > 0 && resolved.Results[0].Status == resolvedStatus && resolved.Results[0].Target != nil {
			sessionID = resolved.Results[0].Target.SessionID
			return
		}
		if !waiting {
			waiting = true
			slog.InfoContext(ctx, "No Rex session to hold the microphone yet, waiting for one", "session", s.opts.Session)
			report(ctx, s.opts, StateNoSession, nil)
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
			return
		case <-time.After(sessionPoll):
		}
	}
}

func (s *session) findOrCreateMicrophone(ctx context.Context) (blockID string, err error) {
	var blocks rexapi.ListBlocksResponse
	err = s.control.Call(ctx, rexapi.MethodListBlocks, rexapi.SessionRequest{
		SessionID: s.sessionID,
	}, &blocks)
	if err != nil {
		return
	}
	for _, block := range blocks.Blocks {
		if block.Flavor == rexapi.MicrophoneFlavor {
			blockID = block.BlockID
			return
		}
	}
	var created rexapi.NewBlockResponse
	err = s.control.Call(ctx, rexapi.MethodNewBlock, rexapi.NewBlockRequest{
		SessionID: s.sessionID,
		Flavor:    rexapi.MicrophoneFlavor,
		Label:     microphoneLabel,
	}, &created)
	if err != nil {
		return
	}
	blockID = created.BlockID
	slog.InfoContext(ctx, "Created a microphone block", "block", blockID)
	return
}

// take makes this connection the block's owner, since only the owner may stream into it.
func (s *session) take(ctx context.Context) (err error) {
	err = s.control.Call(ctx, rexapi.MethodOwnBlock, rexapi.OwnBlockRequest{
		SessionID: s.sessionID,
		BlockIDs: []string{
			s.blockID,
		},
		Mode: rexapi.OwnTake,
	}, nil)
	return
}

func (s *session) loop(ctx context.Context, status rexapi.MicrophoneStatus) (err error) {
	defer s.stopRecording(ctx, errShutdown)
	s.onStatus(ctx, status)
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-s.control.Events:
			if !ok {
				err = s.control.Err(ctx)
				return
			}
			err = s.handleEvent(ctx, event)
			if err != nil {
				return
			}
		case result := <-s.recordingDone(ctx):
			s.onRecordingEnded(ctx, result)
		}
	}
}

func (s *session) handleEvent(ctx context.Context, event rexapi.SessionEvent) (err error) {
	switch event.Event.Type {
	case rexapi.EventBlock:
		var block rexapi.BlockEvent
		err = json.Unmarshal(event.Event.Payload, &block)
		if err != nil {
			err = fmt.Errorf("decode block event: %w", err)
			return
		}
		if block.BlockID != s.blockID || block.Name != rexapi.StatusChangedEvent {
			return
		}
		var status rexapi.MicrophoneStatus
		err = json.Unmarshal(block.Payload, &status)
		if err != nil {
			err = fmt.Errorf("decode microphone status: %w", err)
			return
		}
		s.onStatus(ctx, status)
	case rexapi.EventBlockOwnerChanged:
		var changed rexapi.BlockOwnerChanged
		err = json.Unmarshal(event.Event.Payload, &changed)
		if err != nil {
			err = fmt.Errorf("decode owner change: %w", err)
			return
		}
		if changed.BlockID != s.blockID {
			return
		}
		s.owned = changed.Owner == s.control.ClientID
		if !s.owned && changed.Owner != "" {
			slog.InfoContext(ctx, "Another client took Rex Microphone", "owner", changed.Owner)
		}
	case rexapi.EventBlockClosed:
		var closed rexapi.BlockClosed
		err = json.Unmarshal(event.Event.Payload, &closed)
		if err != nil {
			err = fmt.Errorf("decode block close: %w", err)
			return
		}
		if closed.BlockID == s.blockID {
			err = errors.New("the microphone block closed")
		}
	}
	return
}

func (s *session) onStatus(ctx context.Context, status rexapi.MicrophoneStatus) {
	s.onReadiness(ctx, status)
	if status.Listening == s.listening {
		return
	}
	s.listening = status.Listening
	if s.listening {
		slog.InfoContext(ctx, "A program records from Rex Microphone")
		if !s.holding {
			s.startRecording(ctx)
		}
		return
	}
	slog.InfoContext(ctx, "No program records from Rex Microphone any more")
	s.holding = false
	s.stopRecording(ctx, errListenerGone)
}

// onReadiness reports when Rex Microphone stops or starts being able to play audio, such as while nobody is
// logged in at the remote Mac.
func (s *session) onReadiness(ctx context.Context, status rexapi.MicrophoneStatus) {
	notReady := ""
	if !status.Ready {
		var messages []string
		for _, problem := range status.Problems {
			messages = append(messages, problem.Message)
		}
		notReady = strings.Join(messages, " ")
		if notReady == "" {
			notReady = "Rex Microphone is not ready."
		}
	}
	if notReady == s.notReady {
		return
	}
	s.notReady = notReady
	if notReady != "" {
		slog.WarnContext(ctx, "Rex Microphone is not ready", "problem", notReady)
		report(ctx, s.opts, StateNotReady, errors.New(notReady))
		return
	}
	slog.InfoContext(ctx, "Rex Microphone is ready")
	if s.current == nil {
		report(ctx, s.opts, StateWaiting, nil)
	}
}

func (s *session) startRecording(ctx context.Context) {
	if s.current != nil {
		return
	}
	recCtx, cancel := context.WithCancelCause(ctx)
	r := &recording{
		cancel: cancel,
		done:   make(chan recordingResult, 1),
	}
	s.current = r
	report(ctx, s.opts, StateRecording, nil)
	needTake := !s.owned
	go func() {
		r.done <- s.record(recCtx, needTake)
	}()
}

// stopRecording ends the current recording, if any, and waits until the microphone is off.
func (s *session) stopRecording(ctx context.Context, cause error) {
	if s.current == nil {
		return
	}
	s.current.cancel(cause)
	s.onRecordingEnded(ctx, <-s.current.done)
}

func (s *session) recordingDone(ctx context.Context) (done <-chan recordingResult) {
	if s.current != nil {
		done = s.current.done
	}
	return
}

func (s *session) onRecordingEnded(ctx context.Context, result recordingResult) {
	s.current = nil
	switch {
	case result.reason == stopShutdown:
	case s.notReady != "":
		report(ctx, s.opts, StateNotReady, errors.New(s.notReady))
	default:
		report(ctx, s.opts, StateWaiting, nil)
	}
	switch {
	case result.reason == stopSetupFailed:
		slog.WarnContext(ctx, "Couldn't start streaming the microphone", "err", result.err)
	case result.err != nil:
		slog.WarnContext(ctx, "Microphone OFF", "seconds", float64(result.sent)/bytesPerSecond, "reason", result.reason.String(), "err", result.err)
	default:
		slog.InfoContext(ctx, "Microphone OFF", "seconds", float64(result.sent)/bytesPerSecond, "reason", result.reason.String())
	}
	if result.reason == stopListenerGone || result.reason == stopShutdown || !s.listening {
		return
	}
	s.holding = true
	slog.InfoContext(ctx, "Microphone stays off until the program on the Rex server stops recording")
}

// record runs one recording, from turning the microphone on to turning it off.
//
// The microphone takes about a quarter of a second to deliver its first samples, about as long as opening
// the stream takes, so both start together. Samples captured before the stream is open are dropped rather
// than sent late, since a late start would delay every sample after it.
func (s *session) record(ctx context.Context, needTake bool) (result recordingResult) {
	// The recorder is stopped by closing it, not by ctx: a recorder that ended by itself would look like one
	// that failed.
	audio, err := s.opts.Recorder.Start(context.WithoutCancel(ctx))
	if err != nil {
		result = recordingResult{
			reason: stopSetupFailed,
			err:    fmt.Errorf("start recorder: %w", err),
		}
		return
	}
	slog.InfoContext(ctx, "Microphone ON", "max_duration", s.opts.MaxDuration)
	ready := make(chan *rexapi.MicrophoneStream, 1)
	pumped := make(chan pumpResult, 1)
	go func() {
		pumped <- pump(ctx, audio, ready)
	}()
	var stream *rexapi.MicrophoneStream
	stream, err = s.openStream(ctx, needTake)
	if err != nil {
		result = recordingResult{
			reason: stopSetupFailed,
			err:    err,
		}
		if ctx.Err() != nil {
			result = recordingResult{
				reason: stopCause(ctx),
			}
		}
		_, err = s.stopRecorder(ctx, audio, pumped)
		if err != nil {
			slog.WarnContext(ctx, "Couldn't stop recorder", "err", err)
		}
		return
	}
	ready <- stream

	var limit <-chan time.Time
	if s.opts.MaxDuration > 0 {
		timer := time.NewTimer(s.opts.MaxDuration)
		defer timer.Stop()
		limit = timer.C
	}
	var copied pumpResult
	pumpEnded := false
	select {
	case <-ctx.Done():
		result.reason = stopCause(ctx)
	case <-limit:
		result.reason = stopMaxDuration
	case <-stream.Closed:
		result.reason = stopServerClosed
		result.err = stream.Err(ctx)
	case copied = <-pumped:
		pumpEnded = true
		result.reason = stopRecorderEnded
		result.err = copied.err
	}
	if pumpEnded {
		err = audio.Close()
	} else {
		copied, err = s.stopRecorder(ctx, audio, pumped)
	}
	if err != nil && result.err == nil {
		result.err = err
	}
	result.sent = copied.sent
	if result.reason != stopServerClosed {
		s.finish(ctx, stream)
	}
	return
}

func (s *session) openStream(ctx context.Context, needTake bool) (stream *rexapi.MicrophoneStream, err error) {
	if needTake {
		err = s.take(ctx)
		if err != nil {
			return
		}
	}
	var ticket rexapi.DataConnectResponse
	err = s.control.Call(ctx, rexapi.MethodDataConnect, rexapi.DataConnectRequest{
		SessionID:   s.sessionID,
		BlockID:     s.blockID,
		DataRefID:   rexapi.MicrophoneDataRef,
		Subprotocol: rexapi.MicrophoneSubprotocol,
	}, &ticket)
	if err != nil {
		return
	}
	stream, err = rexapi.OpenMicrophoneStream(ctx, s.socketPath, ticket.Ticket)
	if err != nil {
		err = fmt.Errorf("open microphone stream: %w", err)
	}
	return
}

// stopRecorder turns the microphone off and waits for the pump, which ends with it.
func (s *session) stopRecorder(ctx context.Context, audio io.Closer, pumped <-chan pumpResult) (copied pumpResult, err error) {
	err = audio.Close()
	if err != nil {
		err = fmt.Errorf("stop recorder: %w", err)
	}
	copied = <-pumped
	return
}

func (s *session) finish(ctx context.Context, stream *rexapi.MicrophoneStream) {
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	err := stream.Finish(ctx)
	if err != nil {
		slog.DebugContext(ctx, "Finish microphone stream", "err", err)
	}
}

func (s *session) disown(ctx context.Context) {
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	err := s.control.Call(ctx, rexapi.MethodDisownBlock, rexapi.DisownBlockRequest{
		SessionID: s.sessionID,
		BlockIDs: []string{
			s.blockID,
		},
	}, nil)
	if err != nil {
		slog.DebugContext(ctx, "Give back the microphone block", "err", err)
	}
}

func report(ctx context.Context, opts Options, state State, err error) {
	if opts.OnState != nil {
		opts.OnState(ctx, state, err)
	}
}

// stopCause says why ctx, a recording's context, ended.
func stopCause(ctx context.Context) (reason stopReason) {
	reason = stopShutdown
	if errors.Is(context.Cause(ctx), errListenerGone) {
		reason = stopListenerGone
	}
	return
}

// pump copies the recorder's samples to the stream that ready delivers, dropping those that come before it.
// Closing the recorder is what ends the pump: websocket closes a connection whose write context ends, so ctx
// only bounds each write.
func pump(ctx context.Context, audio io.Reader, ready <-chan *rexapi.MicrophoneStream) (result pumpResult) {
	ctx = context.WithoutCancel(ctx)
	var stream *rexapi.MicrophoneStream
	buf := make([]byte, chunkBytes)
	for {
		n, err := io.ReadFull(audio, buf)
		if stream == nil {
			select {
			case stream = <-ready:
			default:
			}
		}
		if n > 0 && stream != nil {
			writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
			writeErr := stream.Write(writeCtx, buf[:n])
			cancel()
			if writeErr != nil {
				result.err = fmt.Errorf("send samples: %w", writeErr)
				return
			}
			result.sent += int64(n)
		}
		if err != nil {
			// Closing the recorder is how a recording normally ends, and it shows up here as a read error.
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, os.ErrClosed) {
				result.err = fmt.Errorf("read recorder: %w", err)
			}
			return
		}
	}
}

func (r stopReason) String() (s string) {
	switch r {
	case stopListenerGone:
		s = "the program stopped recording"
	case stopMaxDuration:
		s = "time limit"
	case stopServerClosed:
		s = "the Rex server ended the stream"
	case stopRecorderEnded:
		s = "the recorder stopped"
	case stopShutdown:
		s = "shutting down"
	case stopSetupFailed:
		s = "could not start"
	default:
		s = "unknown"
	}
	return
}
