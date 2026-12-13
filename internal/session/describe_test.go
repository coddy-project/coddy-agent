package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/prompts"
)

func TestDescribeFirstPromptUsesSelectedModelAndWorkspace(t *testing.T) {
	cwd := t.TempDir()
	skillDir := filepath.Join(cwd, ".coddy", "skills", "warm-up")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: warm-up\ndescription: Inspect the repository wiring\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request struct {
			Model     string `json:"model"`
			MaxTokens int    `json:"max_tokens"`
			Messages  []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode model request: %v", err)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer selected-key" {
			t.Errorf("selected provider authorization = %q", got)
		}
		if request.Model != "one-shot" || request.MaxTokens != 64 || len(request.Messages) != 2 {
			t.Errorf("unexpected model request: %+v", request)
		} else {
			system, user := request.Messages[0], request.Messages[1]
			if system.Role != "system" || !strings.HasPrefix(system.Content, prompts.Identity) || !strings.Contains(system.Content, "/warm-up: Inspect the repository wiring") {
				t.Errorf("unexpected system message: %+v", system)
			}
			if user.Role != "user" || user.Content != "/warm-up check the routing" {
				t.Errorf("unexpected user message: %+v", user)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"/warm-up - Inspect repository routing\n**Tags:** Tools, Tools, routing"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(srv.Close)

	stream := false
	cfg := &config.Config{
		Providers: []config.ProviderConfig{{Name: "chosen", Type: "openai", APIKey: "selected-key", APIBase: srv.URL + "/v1"}},
		Models:    []config.ModelEntry{{Model: "chosen/one-shot", MaxTokens: 64, Stream: &stream}},
		Agent:     config.Agent{Model: "other/default"},
	}
	short, tags, err := DescribeFirstPrompt(context.Background(), cfg, "other/default", cwd, "/model --once chosen/one-shot /warm-up check the routing")
	if err != nil || short != "Inspect repository routing" || !slices.Equal(tags, []string{"tools", "routing"}) {
		t.Fatalf("description = %q, %v, %v", short, tags, err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("provider calls = %d, want 1", got)
	}
}

func TestDescribeFirstPromptDoesNotUseAnUnselectedModel(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	cfg := &config.Config{
		Providers: []config.ProviderConfig{
			{Name: "global", Type: "openai", APIKey: "global-key", APIBase: srv.URL + "/v1"},
			{Name: "agent", Type: "acp", ACP: &config.ACPProviderConfig{Command: "not-a-real-agent"}},
		},
		Models: []config.ModelEntry{{Model: "global/default"}, {Model: "agent/default"}},
		Agent:  config.Agent{Model: "global/default"},
	}
	for _, model := range []string{"", "missing/model", "agent/default"} {
		short, tags, err := DescribeFirstPrompt(context.Background(), cfg, model, "", "Check the routing")
		if err == nil || short != "" || len(tags) != 0 {
			t.Errorf("model %q: description = %q, %v, %v; want an error and no description", model, short, tags, err)
		}
	}
	for _, text := range []string{" ", "/model global/default"} {
		short, tags, err := DescribeFirstPrompt(context.Background(), cfg, "global/default", "", text)
		if err != nil || short != "" || len(tags) != 0 {
			t.Errorf("text %q: description = %q, %v, %v; want an empty description", text, short, tags, err)
		}
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("unselected default provider calls = %d, want 0", got)
	}
}

func TestDescribeFirstPromptUsesSelectedKimiIdentity(t *testing.T) {
	if !llm.KimiRefreshSupported() {
		t.Skip("managed Kimi credential store unavailable")
	}
	home := t.TempDir()
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KIMI_CODE_HOME", t.TempDir())
	id := "0123456789abcdef0123456789abcdef"
	dir := config.KimiIdentityDir(home, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kimi-global-auth.json"), []byte(`{"access_token":"","generation":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Paths: config.Paths{Home: home},
		Providers: []config.ProviderConfig{
			{Name: "kimi", Type: "kimi"},
			{Name: "selected", Type: "kimi", KimiIdentity: id},
		},
		Models: []config.ModelEntry{{Model: "kimi/default"}, {Model: "selected/example"}},
		Agent:  config.Agent{Model: "kimi/default"},
	}
	_, _, err := DescribeFirstPrompt(context.Background(), cfg, "selected/example", "", "Check the routing")
	if !errors.Is(err, llm.ErrKimiCredentialUnauthorized) {
		t.Fatalf("selected Kimi identity not used: %v", err)
	}
}

func TestDescribePickPhraseRejectsAnswerSentences(t *testing.T) {
	user := strings.Fields("What is in this picture?")
	want := "What is in this picture?"
	for _, reply := range []string{
		"No image has been provided in your message, so I'm unable to",
		"I'm unable to see the image you attached",
		"I can't view images, please describe it",
		"I cannot see any picture here",
		"Sorry, I don't see an attachment in your message",
		"Unfortunately there is no image in this conversation",
		"There is no image attached to your message",
		"Please provide the image you want described",
		"As an AI, I cannot view pictures",
		"К сожалению, я не вижу изображения в сообщении",
		"Я не могу посмотреть картинку",
	} {
		if got := describePickPhraseFromLLM(reply, user); got != want {
			t.Errorf("reply %q: title %q, want %q", reply, got, want)
		}
	}
	// A refusal next to a real phrase leaves the phrase.
	if got := describePickPhraseFromLLM("I'm unable to see the image\nWhat the picture shows", user); got != "What the picture shows" {
		t.Errorf("title %q, want the phrase next to the refusal", got)
	}
	// Titles that merely contain such words are titles.
	for _, title := range []string{
		"Image upload not provided error",
		"Fix sorry page layout",
		"Inline images in the composer",
	} {
		if got := describePickPhraseFromLLM(title, user); got != title {
			t.Errorf("title %q was rejected as an answer (got %q)", title, got)
		}
	}
}

// An underscore is part of a command name: a command named with a trailing
// one is recognised, and a longer word is not taken for a shorter command.
func TestDescribeKeepsTheUnderscoreOfACommandName(t *testing.T) {
	cmds := []describedCommand{{Name: "foo_"}, {Name: "warm_up"}}
	if !describeIsCommandWord("/foo_", cmds) {
		t.Fatal("/foo_ is not recognised as the command foo_")
	}
	if describeIsCommandWord("/warm_up_", cmds) {
		t.Fatal("/warm_up_ is taken for the command warm_up")
	}
}

// The naming call's cap pays for the reasoning tokens an OpenAI-shaped
// backend hides, not only for the phrase it asks for: at 96 a chat on a
// reasoning model came back with finish_reason=length and an empty answer, and
// the new chat kept the first words of its message as a title with no tags.
// The cap leaves room for that reasoning, and a model entry with a narrower
// cap of its own still narrows it.
func TestDescribeTokenLimitKeepsRoomForAReasoningModel(t *testing.T) {
	const model = "neuraldeep/qwen3.8-27b"
	tests := []struct {
		name  string
		entry *config.ModelEntry
		want  int
	}{
		{name: "no entry for the model", want: 512},
		{name: "a model without a cap of its own", entry: &config.ModelEntry{Model: model}, want: 512},
		{name: "a model capped wider", entry: &config.ModelEntry{Model: model, MaxTokens: 8192}, want: 512},
		{name: "a model capped narrower", entry: &config.ModelEntry{Model: model, MaxTokens: 64}, want: 64},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			if tc.entry != nil {
				cfg.Models = []config.ModelEntry{*tc.entry}
			}
			if got := DescribeTokenLimit(cfg, model); got != tc.want {
				t.Fatalf("DescribeTokenLimit = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestDescribeSplitTagsLine(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		wantRest string
		wantTags []string
	}{
		{"no tag line at all", "Refactor memory API", "Refactor memory API", nil},
		{"tags after the phrase", "Refactor memory API\ntags: backend, memory", "Refactor memory API", []string{"backend", "memory"}},
		{"decorated tag line", "Refactor memory API\n**Tags:** Backend, Memory, backend", "Refactor memory API", []string{"backend", "memory"}},
		{"tags before the phrase", "tags: ui\nRefactor memory API", "Refactor memory API", []string{"ui"}},
		{"an empty tag line proposes nothing", "Refactor memory API\ntags:", "Refactor memory API", nil},
		// Lower casing can change how many bytes a rune takes (Ⱥ is two, ⱥ is
		// three), so an offset measured on the lowered copy can run off the
		// front of the original string.
		{"a tag line whose lower case is longer", "Refactor memory API\ntags: ȺȺȺȺȺȺ", "Refactor memory API", []string{"ⱥⱥⱥⱥⱥⱥ"}},
		{"a tag line in another script", "Refactor memory API\nTAGS: Память, Бэкенд", "Refactor memory API", []string{"память", "бэкенд"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rest, tags := describeSplitTagsLine(tc.raw)
			if rest != tc.wantRest {
				t.Fatalf("rest = %q, want %q", rest, tc.wantRest)
			}
			if len(tags) != len(tc.wantTags) {
				t.Fatalf("tags = %v, want %v", tags, tc.wantTags)
			}
			for i := range tags {
				if tags[i] != tc.wantTags[i] {
					t.Fatalf("tags = %v, want %v", tags, tc.wantTags)
				}
			}
		})
	}
}
