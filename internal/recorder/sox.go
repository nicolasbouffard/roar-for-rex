// Package recorder records this Mac's microphone with SoX.
package recorder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"syscall"
	"time"

	"github.com/nicolasbouffard/rex-mic-bridge/internal/tailbuf"
)

// After SIGTERM, rec gets this long to exit before it is killed.
const stopGrace = 2 * time.Second

// Sox records with SoX's rec, in the format Rex Microphone takes: 16 kHz, mono, signed 16-bit little-endian.
type Sox struct {
	// Path is the rec executable; empty means "rec" on PATH.
	Path string
}

type soxStream struct {
	io.ReadCloser
	cmd    *exec.Cmd
	cancel context.CancelFunc
	stderr *tailbuf.Buffer
}

// Start turns the microphone on. Reading the stream returns raw samples; closing it turns the microphone off.
func (s *Sox) Start(ctx context.Context) (stream io.ReadCloser, err error) {
	path := s.Path
	if path == "" {
		path = "rec"
	}
	var cancel context.CancelFunc
	ctx, cancel = context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, path,
		// Quiet about resampling: most Mac microphones refuse 16 kHz, and SoX converts from their rate.
		"-V1", "-q",
		// SoX's default 8 KiB buffer delays the first samples by about half a second; 1 KiB halves that, and
		// lowers the latency of everything after.
		"--buffer", "1024",
		"-t", "raw", "-r", "16000", "-e", "signed", "-b", "16", "-c", "1", "-L", "-",
	)
	cmd.Cancel = func() (err error) {
		err = cmd.Process.Signal(syscall.SIGTERM)
		return
	}
	cmd.WaitDelay = stopGrace
	stderr := &tailbuf.Buffer{}
	cmd.Stderr = stderr
	var stdout io.ReadCloser
	stdout, err = cmd.StdoutPipe()
	if err != nil {
		cancel()
		return
	}
	err = cmd.Start()
	if err != nil {
		cancel()
		err = fmt.Errorf("start %s: %w", path, err)
		return
	}
	stream = &soxStream{
		ReadCloser: stdout,
		cmd:        cmd,
		cancel:     cancel,
		stderr:     stderr,
	}
	return
}

func (s *soxStream) Close() (err error) {
	s.cancel()
	err = s.cmd.Wait()
	// The SIGTERM that cancel sends is how rec is meant to stop, so the exit it causes is not a failure. Wait
	// reports it as the context's error, or as a death by signal.
	var exitErr *exec.ExitError
	if errors.Is(err, context.Canceled) || (errors.As(err, &exitErr) && !exitErr.Exited()) {
		err = nil
	}
	if err != nil {
		err = fmt.Errorf("rec: %w: %s", err, s.stderr.String())
	}
	return
}
