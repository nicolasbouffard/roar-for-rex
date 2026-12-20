// Package tailbuf keeps the last bytes a child process writes to stderr, to quote them when it fails.
package tailbuf

import (
	"strings"
	"sync"
)

const defaultLimit = 4096

// Buffer is an io.Writer that keeps only the last Limit bytes written to it. It is safe for concurrent use.
type Buffer struct {
	Limit int

	mu   sync.Mutex
	data []byte
}

func (b *Buffer) Write(p []byte) (n int, err error) {
	limit := b.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	b.mu.Lock()
	b.data = append(b.data, p...)
	if len(b.data) > limit {
		b.data = b.data[len(b.data)-limit:]
	}
	b.mu.Unlock()
	n = len(p)
	return
}

func (b *Buffer) String() (s string) {
	b.mu.Lock()
	s = strings.TrimSpace(string(b.data))
	b.mu.Unlock()
	return
}
