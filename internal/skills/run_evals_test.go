package skills_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/evalscript"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
)

func TestRunEvalsSkillExamples(t *testing.T) {
	var body string
	for _, s := range skills.Bundled() {
		if skills.CanonicalCommandName(s) == "run-evals" {
			body = s.Content
		}
	}
	examples := regexp.MustCompile("(?s)```javascript\r?\n(.*?)\r?\n```").FindAllStringSubmatch(body, -1)
	want := []string{`{"lines":2}`, `{"mentionsAPI":true,"status":"HTTP/1.1 200 OK"}`, `{"overdue":1,"failed":1}`}
	if len(examples) != len(want) {
		t.Fatalf("got %d script examples, want %d", len(examples), len(want))
	}
	for i, example := range examples {
		got, err := evalscript.Run(t.Context(), example[1], func(_ context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
			switch name + ":" + string(args) {
			case `read:{"path":"README.md"}`:
				return json.RawMessage(`"first\nsecond\n"`), nil
			case `webfetch:{"url":"https://example.org/guide"}`:
				return json.RawMessage(`"API guide"`), nil
			case `http_request:{"url":"https://example.org/api/status"}`:
				return json.RawMessage(`"HTTP/1.1 200 OK\r\n\r\nready"`), nil
			case `billing__list:{}`:
				return json.RawMessage(`[{"id":1,"balance":2},{"id":2,"balance":0},{"id":3,"balance":1}]`), nil
			case `billing__last_payment:{"id":1}`:
				return json.RawMessage(`{"daysAgo":45}`), nil
			case `billing__last_payment:{"id":3}`:
				return nil, fmt.Errorf("unavailable")
			default:
				t.Errorf("unexpected call %s %s", name, args)
				return nil, fmt.Errorf("unknown call")
			}
		})
		if err != nil || string(got) != want[i] {
			t.Errorf("example %d: got %s, %v; want %s", i, got, err, want[i])
		}
	}
}
