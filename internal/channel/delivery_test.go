package channel

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

// fakePlatform stands in for the backend of a channel: it records what the
// host asked and answers as the test tells it.
type fakePlatform struct {
	mu     sync.Mutex
	calls  []fakeCall
	units  func(text string) int
	answer func(fakeCall) (json.RawMessage, error)
}

type fakeCall struct {
	Operation string
	Request   SendRequest
	File      FileRequest
	Step      StepRequest
}

func (p *fakePlatform) Call(_ context.Context, operation string, payload any) (json.RawMessage, error) {
	// What the host hands the backend crosses as JSON, so the fake reads it
	// the way the backend would.
	raw, _ := json.Marshal(payload)
	var request SendRequest
	_ = json.Unmarshal(raw, &request)
	var file FileRequest
	_ = json.Unmarshal(raw, &file)
	var step StepRequest
	_ = json.Unmarshal(raw, &step)
	call := fakeCall{Operation: operation, Request: request, File: file, Step: step}
	p.mu.Lock()
	p.calls = append(p.calls, call)
	units, answer := p.units, p.answer
	p.mu.Unlock()
	switch {
	case operation == OpMeasure:
		return json.Marshal(map[string]any{"ok": true, "units": units(request.Text)})
	case answer == nil:
		return json.Marshal(map[string]any{"ok": true, "message_key": "mid." + request.Key})
	}
	raw, err := answer(call)
	if raw == nil && err == nil {
		return json.Marshal(map[string]any{"ok": true, "message_key": "mid." + request.Key})
	}
	return raw, err
}

func (p *fakePlatform) sent() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var keys []string
	for _, call := range p.calls {
		if call.Operation == OpSend {
			keys = append(keys, call.Request.Key)
		}
	}
	return keys
}

func (p *fakePlatform) count(operation string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	count := 0
	for _, call := range p.calls {
		if call.Operation == operation {
			count++
		}
	}
	return count
}

// refuse is a platform that answers each send with a failure.
func refuse(transient bool, retryAfterMS int) func(fakeCall) (json.RawMessage, error) {
	return func(fakeCall) (json.RawMessage, error) {
		return json.Marshal(map[string]any{"ok": false, "error": map[string]any{
			"code": "unavailable", "transient": transient, "retry_after_ms": retryAfterMS,
		}})
	}
}

// fakeClock is time that passes only when something waits for it.
type fakeClock struct {
	mu    sync.Mutex
	at    time.Time
	waits []time.Duration
}

func (c *fakeClock) clock() clock {
	return clock{
		now: func() time.Time {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.at
		},
		wait: func(_ context.Context, d time.Duration) error {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.waits = append(c.waits, d)
			c.at = c.at.Add(d)
			return nil
		},
	}
}

func (c *fakeClock) waited() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.waits...)
}

var plainLimits = extensions.ChannelLimits{TextUnits: 4000, WritesPerSecond: 2, RequestsPerSecond: 30}

func testChannel(limits extensions.ChannelLimits, features extensions.ChannelFeatures, pauses []int) extensions.ChannelManifest {
	return extensions.ChannelManifest{
		ID: "prod", Driver: "messenger", Limits: &limits, Features: features, Retry: &extensions.ChannelRetry{TextMS: pauses},
	}
}

// newSender is a sender on platform whose time is the test's.
func newSender(platform Platform, channel extensions.ChannelManifest) (*Sender, *fakeClock) {
	sender := NewSender(platform, channel)
	fake := &fakeClock{at: time.Unix(1_700_000_000, 0)}
	sender.clock = fake.clock()
	return sender, fake
}

// withoutSpace is text with every space and line break taken out.
func withoutSpace(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(char rune) bool { return char == ' ' || char == '\n' }), "")
}

// utf16Units is the length of text in UTF-16 code units.
func utf16Units(text string) int { return len(utf16.Encode([]rune(text))) }

func TestSplitAtTheLimitOfThePlatform(t *testing.T) {
	// A unit is a UTF-16 code unit, and an emoji is two of them.
	texts := map[string]string{
		"3999 units": strings.Repeat("a", 3997) + "🙂",
		"4000 units": strings.Repeat("a", 3998) + "🙂",
		"4001 units": strings.Repeat("a", 3999) + "🙂",
	}
	for measure, name := range map[bool]string{false: "counted by the host", true: "measured by the backend"} {
		t.Run(name, func(t *testing.T) {
			platform := &fakePlatform{units: utf16Units}
			sender, _ := newSender(platform, testChannel(plainLimits, extensions.ChannelFeatures{Measure: measure}, nil))
			for _, tc := range []struct {
				text string
				want int
			}{{texts["3999 units"], 1}, {texts["4000 units"], 1}, {texts["4001 units"], 2}} {
				pieces, err := sender.Split(context.Background(), tc.text, "markdown")
				if err != nil || len(pieces) != tc.want {
					t.Fatalf("%d units: %d pieces, %v; want %d", utf16Units(tc.text), len(pieces), err, tc.want)
				}
				joined := strings.Join(pieces, "")
				if joined != tc.text {
					t.Fatalf("the pieces hold %d units of %d", utf16Units(joined), utf16Units(tc.text))
				}
				for _, piece := range pieces {
					if utf16Units(piece) > 4000 {
						t.Fatalf("a piece of %d units went over the limit", utf16Units(piece))
					}
				}
			}
		})
	}
}

func TestSplitCountsTheFormThePlatformTakes(t *testing.T) {
	// Rendering puts an invisible insert of five characters in front of
	// every line, so the platform measures more than the model wrote.
	platform := &fakePlatform{units: func(text string) int {
		return utf16Units(text) + 5*(strings.Count(text, "\n")+1)
	}}
	sender, _ := newSender(platform, testChannel(plainLimits, extensions.ChannelFeatures{Measure: true}, nil))
	text := strings.Repeat("0123456789\n", 400)
	pieces, err := sender.Split(context.Background(), text, "markdown")
	if err != nil || len(pieces) < 2 {
		t.Fatalf("%d pieces, %v", len(pieces), err)
	}
	joined := ""
	for _, piece := range pieces {
		if units := platform.units(piece); units > 4000 {
			t.Fatalf("a piece of %d units on the platform went over the limit", units)
		}
		joined += piece
	}
	if withoutSpace(joined) != withoutSpace(text) {
		t.Fatalf("the pieces hold %d characters of the %d that are not whitespace", len(withoutSpace(joined)), len(withoutSpace(text)))
	}
	// Finding the cuts asked the backend a few dozen times, not once per
	// character.
	if asked := platform.count(OpMeasure); asked > 60 {
		t.Fatalf("the backend was asked %d times", asked)
	}
}

func TestSplitCutsWhereAReaderWould(t *testing.T) {
	limits := extensions.ChannelLimits{TextUnits: 256, WritesPerSecond: 2, RequestsPerSecond: 30}
	paragraph := strings.Repeat("word ", 25) // 125 characters
	for _, tc := range []struct {
		name   string
		text   string
		want   []string
		endsUp func(string) bool
	}{
		{name: "after a paragraph",
			text: paragraph + "\n\n" + paragraph + "\n\n" + paragraph,
			want: []string{paragraph + "\n\n" + paragraph, paragraph}},
		{name: "after a line",
			text:   strings.Repeat("line one\n", 20) + strings.Repeat("line two\n", 20),
			want:   []string{strings.Repeat("line one\n", 20) + strings.Repeat("line two\n", 8), strings.Repeat("line two\n", 12)},
			endsUp: func(piece string) bool { return strings.HasSuffix(piece, "one") || strings.HasSuffix(piece, "two") }},
		{name: "after a word",
			text: strings.Repeat("word ", 100),
			want: []string{strings.TrimSpace(strings.Repeat("word ", 51)), strings.TrimSpace(strings.Repeat("word ", 49))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			platform := &fakePlatform{}
			sender, _ := newSender(platform, testChannel(limits, extensions.ChannelFeatures{}, nil))
			pieces, err := sender.Split(context.Background(), tc.text, "markdown")
			if err != nil || len(pieces) != len(tc.want) {
				t.Fatalf("%d pieces %v, want %d", len(pieces), err, len(tc.want))
			}
			for index, piece := range pieces {
				if want := strings.TrimRight(tc.want[index], " \t\n"); piece != want {
					t.Fatalf("piece %d is %q, want %q", index, piece, want)
				}
			}
		})
	}
}

func TestSendTriesAgainWhileThePlatformIsDown(t *testing.T) {
	platform := &fakePlatform{}
	down := 2
	platform.answer = func(fakeCall) (json.RawMessage, error) {
		if down > 0 {
			down--
			return refuse(true, 0)(fakeCall{})
		}
		return json.RawMessage(`{"ok":true,"message_key":"mid.1"}`), nil
	}
	sender, clock := newSender(platform, testChannel(plainLimits, extensions.ChannelFeatures{}, []int{1000, 2000, 4000}))
	sent, pending, err := sender.Send(context.Background(), "user:1", "turn_1", "hello", "markdown", "")
	if err != nil || sent != 1 || len(pending) != 0 || platform.count(OpSend) != 3 {
		t.Fatalf("sent %d, pending %v, err %v, %d tries", sent, pending, err, platform.count(OpSend))
	}
	// Each of the two failed tries was followed by a pause of the channel.
	if waits := clock.waited(); len(waits) != 2 || waits[0] != time.Second || waits[1] != 2*time.Second {
		t.Fatalf("waits %v", waits)
	}
}

func TestSendTakesThePauseThePlatformNames(t *testing.T) {
	platform := &fakePlatform{answer: refuse(true, 9000)}
	sender, clock := newSender(platform, testChannel(plainLimits, extensions.ChannelFeatures{}, []int{1000, 2000}))
	_, pending, err := sender.Send(context.Background(), "user:1", "turn_1", "hello", "markdown", "")
	if !TransientFailure(err) || len(pending) != 1 || pending[0].Text != "hello" || platform.count(OpSend) != 3 {
		t.Fatalf("a platform that stays down: %v after %d tries, pending %v", err, platform.count(OpSend), pending)
	}
	// The pause the platform named, and not the one the channel declared.
	if waits := clock.waited(); len(waits) != 2 || waits[0] != 9*time.Second {
		t.Fatalf("waits %v", waits)
	}
	// A pause the platform names is held to ten minutes.
	platform = &fakePlatform{answer: refuse(true, 3_600_000)}
	sender, clock = newSender(platform, testChannel(plainLimits, extensions.ChannelFeatures{}, []int{1000, 2000}))
	_, _, _ = sender.Send(context.Background(), "user:1", "turn_1", "hello", "markdown", "")
	if waits := clock.waited(); len(waits) != 2 || waits[0] != maxFailureWait {
		t.Fatalf("an hour of a pause became %v", waits)
	}
}

func TestSendStopsAtARefusalAndTriesAnInstanceThatDied(t *testing.T) {
	for _, tc := range []struct {
		name      string
		answer    func(fakeCall) (json.RawMessage, error)
		transient bool
		tries     int
	}{
		{name: "a refusal", answer: refuse(false, 0), transient: false, tries: 1},
		{name: "an answer that is not JSON", answer: func(fakeCall) (json.RawMessage, error) { return json.RawMessage(`{`), nil }, transient: true, tries: 3},
		{name: "an answer that is neither ok nor an error", answer: func(fakeCall) (json.RawMessage, error) { return json.RawMessage(`{"sent":true}`), nil }, transient: true, tries: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			platform := &fakePlatform{answer: tc.answer}
			sender, _ := newSender(platform, testChannel(plainLimits, extensions.ChannelFeatures{}, []int{1000, 2000}))
			sent, pending, err := sender.Send(context.Background(), "user:1", "turn_1", "hello", "markdown", "")
			if sent != 0 || len(pending) != 1 || pending[0].Text != "hello" || err == nil || TransientFailure(err) != tc.transient || platform.count(OpSend) != tc.tries {
				t.Fatalf("sent %d, pending %v, err %v, transient %v, %d tries", sent, pending, err, TransientFailure(err), platform.count(OpSend))
			}
		})
	}
	platform := &brokenPlatform{}
	sender, _ := newSender(platform, testChannel(plainLimits, extensions.ChannelFeatures{}, []int{1000, 2000}))
	_, _, err := sender.Send(context.Background(), "user:1", "turn_1", "hello", "markdown", "")
	if !TransientFailure(err) || platform.calls != 3 {
		t.Fatalf("a backend whose instance died: %v after %d tries", err, platform.calls)
	}
}

// brokenPlatform is a backend every call of which fails before it answers.
type brokenPlatform struct{ calls int }

func (p *brokenPlatform) Call(context.Context, string, any) (json.RawMessage, error) {
	p.calls++
	return nil, errors.New("module closed with exit_code(2)")
}

func TestSendKeepsTheDistanceOfTheChannel(t *testing.T) {
	platform := &fakePlatform{}
	sender, clock := newSender(platform, testChannel(plainLimits, extensions.ChannelFeatures{}, []int{1000}))
	ctx := context.Background()
	for _, sent := range []struct{ conversation, key string }{{"user:1", "turn_1"}, {"user:1", "turn_2"}} {
		if _, _, err := sender.Send(ctx, sent.conversation, sent.key, "hello", "markdown", ""); err != nil {
			t.Fatal(err)
		}
	}
	// Two writes a second to one conversation: the second waits half a
	// second, which is longer than the distance of the channel's calls.
	if waits := clock.waited(); len(waits) != 1 || waits[0] != 500*time.Millisecond {
		t.Fatalf("waits %v", waits)
	}
	if _, _, err := sender.Send(ctx, "user:2", "turn_3", "hello", "markdown", ""); err != nil {
		t.Fatal(err)
	}
	// Another conversation is written to as soon as the channel may make
	// its next call: thirty of them a second. The half second just waited
	// covers most of that distance, and a thirty-third of a second is left.
	if waits := clock.waited(); len(waits) != 2 || waits[1] != time.Second/30 {
		t.Fatalf("waits %v", waits)
	}
}

func TestSendStopsWhereItFailsAndSaysHowFarItGot(t *testing.T) {
	platform := &fakePlatform{}
	platform.answer = func(call fakeCall) (json.RawMessage, error) {
		if call.Operation == OpSend && call.Request.Key == "turn_1:2" {
			return refuse(false, 0)(call)
		}
		return nil, nil
	}
	limits := plainLimits
	limits.TextUnits = 10
	sender, _ := newSender(platform, testChannel(limits, extensions.ChannelFeatures{}, []int{1000}))
	sent, pending, err := sender.Send(context.Background(), "user:1", "turn_1", "one two three four five", "markdown", "")
	if sent != 1 || err == nil {
		t.Fatalf("sent %d, err %v", sent, err)
	}
	if keys := platform.sent(); len(keys) != 2 || keys[0] != "turn_1" || keys[1] != "turn_1:2" {
		t.Fatalf("sent keys %v", keys)
	}
	// The failed piece and the one after it keep the keys they would have gone
	// under. Parking these entries cannot send the first piece a second time.
	if len(pending) != 2 || pending[0].Key != "turn_1:2" || pending[0].Text != "three" || pending[1].Key != "turn_1:3" || pending[1].Text != "four five" {
		t.Fatalf("what is left is %+v", pending)
	}
}
