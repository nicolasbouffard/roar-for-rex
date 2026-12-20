// Package rexapi speaks the parts of the Rex server API that rex-mic-bridge needs.
//
// The wire format below is not documented by Rex as a client library. It was read from the control and data
// streams that the rex CLI (1.1.0-preview.1, API revision 57) exchanges with a server, and from the schemas
// that `rex api describe` prints.
package rexapi

import (
	"encoding/json"
	"fmt"
)

// MessageType is the "type" field of a rex.control.v1 message.
type MessageType string

const (
	MessageHello    MessageType = "hello"
	MessageWelcome  MessageType = "welcome"
	MessageRequest  MessageType = "request"
	MessageResponse MessageType = "response"
	MessageEvent    MessageType = "event"
)

// EventType is the "type" field of an event payload, at either nesting level.
type EventType string

const (
	EventSession           EventType = "session_event"
	EventBlock             EventType = "block_event"
	EventBlockOwnerChanged EventType = "block_owner_changed"
	EventBlockClosed       EventType = "block_closed"
)

// TargetKind is a kind of target that target.resolve can look up.
type TargetKind string

const (
	TargetSession TargetKind = "session"
)

// OwnMode says how session.own_block claims a block.
type OwnMode string

const (
	OwnTake OwnMode = "take"
)

const (
	ControlSubprotocol    = "rex.control.v1"
	MicrophoneSubprotocol = "rex.data.audio.microphone.pcm16k.v1"
	MicrophoneFlavor      = "com.superlogical.audio.microphone"
	MicrophoneDataRef     = "audio"
	StatusChangedEvent    = "status_changed"
	BlockStatusMethod     = "status"
	// APIRevision is the revision this client was written against. Microphone blocks appeared in revision 40
	// and their current stream format is unchanged since 41, so older servers are refused.
	APIRevision    = 57
	MinAPIRevision = 41
)

const (
	MethodTargetResolve = "target.resolve"
	MethodSessionAttach = "session.attach"
	MethodListBlocks    = "session.list_blocks"
	MethodNewBlock      = "session.new_block"
	MethodOwnBlock      = "session.own_block"
	MethodDisownBlock   = "session.disown_block"
	MethodBlockMethod   = "block.method"
	MethodDataConnect   = "data.connect"
)

type ClientInfo struct {
	Kind     string `json:"kind"`
	Platform string `json:"platform"`
	Name     string `json:"name"`
	Version  string `json:"version"`
}

type Hello struct {
	Type        MessageType `json:"type"`
	Client      ClientInfo  `json:"client"`
	APIRevision int         `json:"api_revision"`
}

type Request struct {
	Type    MessageType `json:"type"`
	ID      string      `json:"id"`
	Method  string      `json:"method"`
	Payload any         `json:"payload"`
}

// Incoming is any message the server sends on the control stream; which fields are set depends on Type.
type Incoming struct {
	Type        MessageType     `json:"type"`
	ID          string          `json:"id,omitempty"`
	Seq         int64           `json:"seq,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	Error       *ResponseError  `json:"error,omitempty"`
	APIRevision int             `json:"api_revision,omitempty"`
	Client      *WelcomeClient  `json:"client,omitempty"`
}

type WelcomeClient struct {
	ID string `json:"id"`
}

type ResponseError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

// Event is the payload of an event message, and also the event a session_event carries.
type Event struct {
	Type    EventType       `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type SessionEvent struct {
	SessionID string `json:"session_id"`
	Event     Event  `json:"event"`
}

type BlockEvent struct {
	BlockID     string          `json:"block_id"`
	CreatorName string          `json:"creator_name"`
	Name        string          `json:"name"`
	Payload     json.RawMessage `json:"payload"`
}

type BlockOwnerChanged struct {
	BlockID  string `json:"block_id"`
	Owner    string `json:"owner,omitempty"`
	Previous string `json:"previous,omitempty"`
	Reason   string `json:"reason"`
}

type BlockClosed struct {
	BlockID string `json:"block_id"`
}

type MicrophoneStatus struct {
	Flavor    string              `json:"flavor"`
	Ready     bool                `json:"ready"`
	Backend   string              `json:"backend,omitempty"`
	Device    string              `json:"device,omitempty"`
	Listening bool                `json:"listening"`
	Source    *MicrophoneSource   `json:"source,omitempty"`
	Problems  []MicrophoneProblem `json:"problems,omitempty"`
}

type MicrophoneSource struct {
	ClientID  string `json:"client_id"`
	Streaming bool   `json:"streaming"`
}

type MicrophoneProblem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type TargetResolveRequest struct {
	Kinds   []TargetKind `json:"kinds"`
	Queries []string     `json:"queries"`
}

type TargetResolveResponse struct {
	Results []TargetResult `json:"results"`
}

type TargetResult struct {
	Query  string  `json:"query"`
	Status string  `json:"status"`
	Target *Target `json:"target,omitempty"`
}

type Target struct {
	Kind      TargetKind `json:"kind"`
	SessionID string     `json:"session_id,omitempty"`
	Label     string     `json:"label,omitempty"`
}

type SessionRequest struct {
	SessionID string `json:"session_id"`
}

type ListBlocksResponse struct {
	Blocks []BlockInfo `json:"blocks"`
}

type BlockInfo struct {
	BlockID     string `json:"block_id"`
	Label       string `json:"label"`
	CreatorName string `json:"creator_name"`
	Flavor      string `json:"flavor"`
	Owner       string `json:"owner,omitempty"`
}

type NewBlockRequest struct {
	SessionID string `json:"session_id"`
	Flavor    string `json:"flavor"`
	Label     string `json:"label"`
}

type NewBlockResponse struct {
	BlockID string `json:"block_id"`
}

type OwnBlockRequest struct {
	SessionID string   `json:"session_id"`
	BlockIDs  []string `json:"block_ids"`
	Mode      OwnMode  `json:"mode"`
}

type DisownBlockRequest struct {
	SessionID string   `json:"session_id"`
	BlockIDs  []string `json:"block_ids"`
}

type BlockMethodRequest struct {
	SessionID string `json:"session_id"`
	BlockID   string `json:"block_id"`
	Method    string `json:"method"`
}

type DataConnectRequest struct {
	SessionID   string `json:"session_id"`
	BlockID     string `json:"block_id"`
	DataRefID   string `json:"data_ref_id"`
	Subprotocol string `json:"subprotocol"`
}

type DataConnectResponse struct {
	Ticket      string `json:"ticket"`
	ExpiresInMs int64  `json:"expires_in_ms"`
}

func (e *ResponseError) Error() (s string) {
	s = fmt.Sprintf("%s (status=%d code=%s)", e.Message, e.Status, e.Code)
	return
}
