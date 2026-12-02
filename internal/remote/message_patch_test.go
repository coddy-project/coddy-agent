package remote

import (
	"context"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

type messagePatchCapture struct{ update any }

func (s *messagePatchCapture) SendSessionUpdate(_ string, update interface{}) error {
	s.update = update
	return nil
}
func (s *messagePatchCapture) RequestPermission(context.Context, acp.PermissionRequestParams) (*acp.PermissionResult, error) {
	return nil, nil
}
func (s *messagePatchCapture) RequestQuestion(context.Context, acp.QuestionRequestParams) (*acp.QuestionResult, error) {
	return nil, nil
}

func TestRemoteMessagePatchForwardsAsACP(t *testing.T) {
	sender := &messagePatchCapture{}
	turn := &turnStream{sessionID: "sess_remote", sender: sender}
	if err := turn.onFrame(sseFrame{event: "message_patch", data: `{"messageId":"msg_1","revision":3,"patches":[{"op":"append","text":"new"}]}`}); err != nil {
		t.Fatal(err)
	}
	update, ok := sender.update.(acp.MessagePatchUpdate)
	if !ok || update.SessionUpdate != acp.UpdateTypeMessagePatch || update.Revision != 3 {
		t.Fatalf("update: %+v", sender.update)
	}
}
