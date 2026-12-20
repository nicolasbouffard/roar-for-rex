package rexapi

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The Rex server is a separate program that upgrades on its own schedule: these tests pin the exact messages
// this client sends, as the rex CLI sends them.
func TestMarshalRequests(t *testing.T) {
	tests := []struct {
		name    string
		message any
		want    string
	}{
		{
			name: "Hello",
			message: Hello{
				Type: MessageHello,
				Client: ClientInfo{
					Kind:     "cli",
					Platform: "darwin",
					Name:     "rex-mic-bridge",
					Version:  "dev",
				},
				APIRevision: 57,
			},
			want: `{"type":"hello","client":{"kind":"cli","platform":"darwin","name":"rex-mic-bridge","version":"dev"},"api_revision":57}`,
		},
		{
			name: "Target resolve",
			message: Request{
				Type:   MessageRequest,
				ID:     "control-1",
				Method: MethodTargetResolve,
				Payload: TargetResolveRequest{
					Kinds: []TargetKind{
						TargetSession,
					},
					Queries: []string{
						"",
					},
				},
			},
			want: `{"type":"request","id":"control-1","method":"target.resolve","payload":{"kinds":["session"],"queries":[""]}}`,
		},
		{
			name: "Session attach",
			message: Request{
				Type:   MessageRequest,
				ID:     "control-2",
				Method: MethodSessionAttach,
				Payload: SessionRequest{
					SessionID: "session:11111111-1111-7111-8111-111111111111",
				},
			},
			want: `{"type":"request","id":"control-2","method":"session.attach","payload":{"session_id":"session:11111111-1111-7111-8111-111111111111"}}`,
		},
		{
			name: "New block",
			message: NewBlockRequest{
				SessionID: "session:s1",
				Flavor:    MicrophoneFlavor,
				Label:     "microphone",
			},
			want: `{"session_id":"session:s1","flavor":"com.superlogical.audio.microphone","label":"microphone"}`,
		},
		{
			name: "Own block",
			message: OwnBlockRequest{
				SessionID: "session:s1",
				BlockIDs: []string{
					"block:mic",
				},
				Mode: OwnTake,
			},
			want: `{"session_id":"session:s1","block_ids":["block:mic"],"mode":"take"}`,
		},
		{
			name: "Disown block",
			message: DisownBlockRequest{
				SessionID: "session:s1",
				BlockIDs: []string{
					"block:mic",
				},
			},
			want: `{"session_id":"session:s1","block_ids":["block:mic"]}`,
		},
		{
			name: "Block status",
			message: BlockMethodRequest{
				SessionID: "session:s1",
				BlockID:   "block:mic",
				Method:    BlockStatusMethod,
			},
			want: `{"session_id":"session:s1","block_id":"block:mic","method":"status"}`,
		},
		{
			name: "Data connect",
			message: DataConnectRequest{
				SessionID:   "session:s1",
				BlockID:     "block:mic",
				DataRefID:   MicrophoneDataRef,
				Subprotocol: MicrophoneSubprotocol,
			},
			want: `{"session_id":"session:s1","block_id":"block:mic","data_ref_id":"audio","subprotocol":"rex.data.audio.microphone.pcm16k.v1"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.message)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

// A status_changed event in the shape a Rex server sends it while a client streams into the microphone.
func TestUnmarshalStatusEvent(t *testing.T) {
	data := `{"type":"event","seq":4,"payload":{"type":"session_event","payload":{"session_id":"session:11111111-1111-7111-8111-111111111111","event":{"type":"block_event","payload":{"block_id":"block:22222222-2222-7222-8222-222222222222","creator_name":"com.superlogical.audio","name":"status_changed","payload":{"flavor":"microphone","ready":true,"backend":"coreaudio_driver","device":"Rex Microphone","listening":false,"source":{"client_id":"client:33333333-3333-7333-8333-333333333333","streaming":true}}}}}}}`

	var msg Incoming
	require.NoError(t, json.Unmarshal([]byte(data), &msg))
	assert.Equal(t, MessageEvent, msg.Type)
	assert.Equal(t, int64(4), msg.Seq)

	var outer Event
	require.NoError(t, json.Unmarshal(msg.Payload, &outer))
	assert.Equal(t, EventSession, outer.Type)

	var session SessionEvent
	require.NoError(t, json.Unmarshal(outer.Payload, &session))
	assert.Equal(t, "session:11111111-1111-7111-8111-111111111111", session.SessionID)
	assert.Equal(t, EventBlock, session.Event.Type)

	var block BlockEvent
	require.NoError(t, json.Unmarshal(session.Event.Payload, &block))
	assert.Equal(t, "block:22222222-2222-7222-8222-222222222222", block.BlockID)
	assert.Equal(t, "com.superlogical.audio", block.CreatorName)
	assert.Equal(t, "status_changed", block.Name)

	var status MicrophoneStatus
	require.NoError(t, json.Unmarshal(block.Payload, &status))
	assert.Equal(t, MicrophoneStatus{
		Flavor:    "microphone",
		Ready:     true,
		Backend:   "coreaudio_driver",
		Device:    "Rex Microphone",
		Listening: false,
		Source: &MicrophoneSource{
			ClientID:  "client:33333333-3333-7333-8333-333333333333",
			Streaming: true,
		},
	}, status)
}

func TestUnmarshalErrorResponse(t *testing.T) {
	data := `{"type":"response","id":"control-1","seq":0,"error":{"code":"session_not_found","message":"session session:44444444-4444-7444-8444-444444444444 not found","status":404}}`

	var msg Incoming
	require.NoError(t, json.Unmarshal([]byte(data), &msg))
	assert.Equal(t, Incoming{
		Type: MessageResponse,
		ID:   "control-1",
		Error: &ResponseError{
			Code:    "session_not_found",
			Message: "session session:44444444-4444-7444-8444-444444444444 not found",
			Status:  404,
		},
	}, msg)
	assert.Equal(t, "session session:44444444-4444-7444-8444-444444444444 not found (status=404 code=session_not_found)", msg.Error.Error())
}
