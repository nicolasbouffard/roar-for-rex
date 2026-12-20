package appio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nicolasbouffard/roar-for-rex/internal/bridge"
)

// The macOS app decodes these lines: this pins their exact shape and the state numbers it mirrors.
func TestReportWritesOneJSONLinePerState(t *testing.T) {
	var out bytes.Buffer
	reporter := NewReporter(context.Background(), &out)

	reporter.Report(context.Background(), bridge.StateConnecting, nil)
	reporter.Report(context.Background(), bridge.StateWaiting, nil)
	reporter.Report(context.Background(), bridge.StateRecording, nil)
	reporter.Report(context.Background(), bridge.StateDisconnected, errors.New("ssh exited"))
	reporter.Report(context.Background(), bridge.StateNotReady, errors.New("nobody is logged in"))
	reporter.Report(context.Background(), bridge.StateNoSession, nil)

	assert.Equal(t, `{"state":1}
{"state":2}
{"state":3}
{"state":4,"error":"ssh exited"}
{"state":5,"error":"nobody is logged in"}
{"state":6}
`, out.String())
}

func TestStdinRecorderHandsOutOnlyWhatArrivesWhileRecording(t *testing.T) {
	in, app := io.Pipe()
	recorder := NewStdinRecorder(context.Background(), in)

	// Nothing records yet: this is dropped. The second write returns only once the reader came back for
	// more, so "before" has been handled by then; whether "-" is depends on timing, so it may show up.
	_, err := app.Write([]byte("before"))
	require.NoError(t, err)
	_, err = app.Write([]byte("-"))
	require.NoError(t, err)

	stream, err := recorder.Start(context.Background())
	require.NoError(t, err)
	go func() {
		_, writeErr := app.Write([]byte("during"))
		assert.NoError(t, writeErr)
	}()
	var got []byte
	chunk := make([]byte, 16)
	for !bytes.HasSuffix(got, []byte("during")) {
		var n int
		n, err = stream.Read(chunk)
		require.NoError(t, err)
		got = append(got, chunk[:n]...)
	}
	assert.Contains(t, []string{
		"during",
		"-during",
	}, string(got))

	require.NoError(t, stream.Close())
	_, err = stream.Read(chunk)
	assert.Equal(t, io.EOF, err)
}

func TestStdinRecorderEndsWithTheApp(t *testing.T) {
	in, app := io.Pipe()
	recorder := NewStdinRecorder(context.Background(), in)
	stream, err := recorder.Start(context.Background())
	require.NoError(t, err)

	require.NoError(t, app.Close())

	select {
	case <-recorder.Done:
	case <-time.After(time.Second):
		t.Fatal("Done stayed open after the app closed standard input")
	}
	_, err = stream.Read(make([]byte, 1))
	assert.Equal(t, io.EOF, err)
	_, err = recorder.Start(context.Background())
	assert.EqualError(t, err, "the app stopped sending audio")
}
