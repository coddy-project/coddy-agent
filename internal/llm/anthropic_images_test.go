package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func anthropicTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func anthropicTestImage(name string, data []byte) ImagePart {
	return ImagePart{Name: name, DataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)}
}

func TestPromptCacheAnthropicImageLimitsKeepHistory(t *testing.T) {
	const maxBytes = 15 * (1 << 18)
	p := newAnthropicProvider("claude-sonnet-4-5", "", "", nil, 8192, 0, "", "")
	padded := make([]byte, maxBytes+1)
	copy(padded, anthropicTestPNG(t, 1, 1))
	atLimit := anthropicTestImage("at-limit.png", padded[:maxBytes])
	overLimit := anthropicTestImage("over-limit.png", padded)
	// CR/LF do not count as base64 digits, even when the encoded payload
	// would appear to be over the limit by length alone.
	for _, part := range []*ImagePart{&atLimit, &overLimit} {
		part.DataURL = part.DataURL[:64] + "\r\n" + part.DataURL[64:]
	}
	wide := anthropicTestImage("wide.png", anthropicTestPNG(t, 8001, 1))
	tall := anthropicTestImage("tall.png", anthropicTestPNG(t, 1, 8001))
	allowed := anthropicTestImage("allowed.png", anthropicTestPNG(t, 8000, 1))
	remote := ImagePart{Name: "remote.png", DataURL: "https://example.com/image.png"}
	parts := []ImagePart{atLimit, overLimit, wide, tall, allowed, remote}
	history := []Message{{Role: RoleUser, Content: "old prompt", ImageParts: append([]ImagePart(nil), parts...)}, {Role: RoleAssistant, Content: "reply"}, {Role: RoleUser, Content: "new prompt"}}

	first, err := p.requestParams(history[:1], nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.requestParams(history, nil)
	if err != nil {
		t.Fatal(err)
	}
	blocks := second.Messages[0].Content
	if len(blocks) != 4 || blocks[0].OfText == nil || blocks[1].OfImage == nil || blocks[2].OfImage == nil || blocks[3].OfImage == nil {
		t.Fatalf("got %d blocks; want text and the three allowed images", len(blocks))
	}
	for _, want := range []string{"old prompt", "over-limit.png", "3.75 MiB", "wide.png", "tall.png", "8000 pixels", "Anthropic", "attach"} {
		if !strings.Contains(blocks[0].OfText.Text, want) {
			t.Errorf("projection lacks %q: %s", want, blocks[0].OfText.Text)
		}
	}
	for i, allowed := range []ImagePart{atLimit, allowed} {
		_, _, payload := parseDataURL(allowed.DataURL)
		if blocks[i+1].OfImage.Source.OfBase64 == nil || blocks[i+1].OfImage.Source.OfBase64.Data != payload {
			t.Errorf("allowed image %s did not survive projection", allowed.Name)
		}
	}
	if src := blocks[3].OfImage.Source.OfURL; src == nil || src.URL != remote.DataURL {
		t.Error("HTTPS image did not survive projection")
	}
	if first.Messages[0].Content[0].OfText.Text != blocks[0].OfText.Text || first.Messages[0].Content[3].OfImage.CacheControl.Type != "ephemeral" || second.Messages[2].Content[0].OfText.CacheControl.Type != "ephemeral" {
		t.Error("replay changed the projected text or lost a cache mark")
	}
	if history[0].Content != "old prompt" || len(history[0].ImageParts) != len(parts) {
		t.Fatal("projection changed the stored message")
	}
	for i := range parts {
		if history[0].ImageParts[i] != parts[i] {
			t.Fatalf("projection changed stored image %d", i)
		}
	}

	openai := newOpenAIProvider("gpt-4o", "key", "", nil, 0, 0, "", "")
	raw, err := json.Marshal(openai.buildParams(history, nil, false).Messages[0])
	if err != nil {
		t.Fatal(err)
	}
	encodedURL, err := json.Marshal(overLimit.DataURL)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(raw, []byte(`"type":"image_url"`)) != len(parts) || !bytes.Contains(raw, encodedURL) {
		t.Error("OpenAI did not receive the original images after switching")
	}

	p.openCodeMessages = true
	_, conv, err := p.splitMessages(history)
	if err != nil {
		t.Fatal(err)
	}
	if len(conv[0].Content) != 1+len(parts) || conv[0].Content[0].OfText.Text != "old prompt" {
		t.Error("OpenCode Messages received the Anthropic projection")
	}
}

func TestAnthropicImageLimitsReachStreamingAndBlockingRequests(t *testing.T) {
	wide := anthropicTestImage("wide.png", anthropicTestPNG(t, 8001, 1))
	history := []Message{{Role: RoleUser, ImageParts: []ImagePart{wide}}, {Role: RoleAssistant, Content: "reply"}, {Role: RoleUser, Content: "after switch"}}
	for _, provider := range []string{"anthropic stream", "anthropic blocking", "kimi"} {
		t.Run(provider, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				wantImage := provider == "kimi"
				if bytes.Contains(body, []byte(`"type":"image"`)) != wantImage || bytes.Contains(body, []byte("wide.png")) == wantImage {
					t.Errorf("incorrect image projection for %s: %.400s", provider, body)
				}
				if provider == "anthropic stream" {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, anthropicTextAnswerSSE("Answer."))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"type":"message","content":[{"type":"text","text":"Answer."}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
			}))
			defer srv.Close()
			var resp *Response
			var err error
			if provider == "kimi" {
				tr := &KimiInferenceTransport{endpoint: srv.URL, client: srv.Client(), anthropic: true, source: func(context.Context) (string, error) { return "token", nil }}
				resp, err = newKimiAnthropicProvider(tr, ProviderInput{Model: "model"}).Complete(t.Context(), history, nil)
			} else {
				p := newAnthropicProvider("claude-sonnet-4-5", "key", srv.URL, srv.Client(), 8192, 0, "", "")
				if provider == "anthropic blocking" {
					p.blocking = true
					resp, err = p.Complete(t.Context(), history, nil)
				} else {
					resp, err = p.Stream(t.Context(), history, nil, nil)
				}
			}
			if err != nil || resp == nil || resp.Content != "Answer." {
				t.Fatalf("response = %#v, error = %v", resp, err)
			}
		})
	}
}
