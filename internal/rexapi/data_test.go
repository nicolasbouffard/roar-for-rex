package rexapi

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A ticket and the frame that opens a data stream with it: a 0x01 byte, then the ticket's raw bytes.
func TestEncodeTicketFrame(t *testing.T) {
	frame, err := encodeTicketFrame(context.Background(), "AAECAwQFBgcICQoLDA0ODw")
	require.NoError(t, err)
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
	}, frame)
}

func TestEncodeTicketFrameRejectsWrongLength(t *testing.T) {
	_, err := encodeTicketFrame(context.Background(), "AAAA")
	require.EqualError(t, err, `ticket "AAAA" has 3 bytes, want 16`)
}
