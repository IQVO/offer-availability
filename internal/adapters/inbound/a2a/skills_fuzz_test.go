package a2a

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
)

// answerEnvelope runs one text-part request through answer and decodes the reply's data part.
func answerEnvelope(t *testing.T, deps Deps, text string) envelope {
	t.Helper()
	ec := &a2asrv.ExecutorContext{Message: a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart(text))}
	msg, ok := answer(context.Background(), deps, ec).(*a2a.Message)
	if !ok || msg == nil || len(msg.Parts) == 0 {
		t.Fatalf("answer(%q) is not a message with parts", text)
	}
	raw, err := partJSON(msg.Parts[0])
	if err != nil {
		t.Fatalf("answer(%q): the first reply part is not JSON: %v", text, err)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("answer(%q): the reply envelope does not decode: %v", text, err)
	}
	return env
}

// FuzzAnswerSkillRequest: any text a client sends as the first part is ANSWERED, never raised:
// the reply is exactly one of a result or a problem, and a problem is a client-side or
// not-found one (400, 404, 422), never an internal error (500) and never a panic.
func FuzzAnswerSkillRequest(f *testing.F) {
	for _, s := range []string{
		``, `{}`, `{"skill":"check_availability"}`, `{"skill":"check_availability","arguments":{"nodeId":"node-a"}}`,
		`{"skill":"check_availability","arguments":{"catalogItemId":"x","limit":0}}`,
		`{"skill":"check_availability","arguments":{"nodeId":"node-a","limit":1,"after":"zzz"}}`,
		`{"skill":"check_availability","arguments":{"nodeId":"node-a","limit":-1}}`,
		`{"skill":"feed_outcome","arguments":{"feedId":"feed-7"}}`, `{"skill":"feed_outcome","arguments":{"feedId":"nope"}}`,
		`{"skill":"nope"}`, `{"skill":"feed_outcome","arguments":[]}`, `{"skill":"feed_outcome","extra":1}`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		h := seededWorld(t)
		env := answerEnvelope(t, h.deps, text)
		if (env.Data == nil) == (env.Problem == nil) {
			t.Fatalf("answer(%q): want exactly one of data or problem, got %+v", text, env)
		}
		if env.Problem != nil {
			switch env.Problem.Status {
			case 400, 404, 422:
			default:
				t.Fatalf("answer(%q): problem status %d (%s): %s", text, env.Problem.Status, env.Problem.Type, env.Problem.Detail)
			}
		}
	})
}
