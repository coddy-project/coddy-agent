//go:build gateway || gateway.pachca

package pachca

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/EvilFreelancer/coddy-agent/internal/pachcafake"
)

func TestSplitMessageUTF8(t *testing.T) {
	for _, char := range []string{"a", "я", "界", "𐍈"} {
		t.Run(char, func(t *testing.T) {
			text := strings.Repeat("a", 40000-len(char)) + char
			if got := splitMessage(text, 40000); len(got) != 1 || got[0] != text {
				t.Fatal("split a message that fits")
			}
			text = "a" + text
			got := splitMessage(text, 40000)
			if len(got) != 2 || strings.Join(got, "") != text {
				t.Fatalf("want two lossless chunks, got %d", len(got))
			}
			for _, chunk := range got {
				if len(chunk) > 40000 || !utf8.ValidString(chunk) {
					t.Fatalf("invalid chunk of %d bytes", len(chunk))
				}
			}
		})
	}
}

func TestSplitMessageFencedBytes(t *testing.T) {
	text := "```go\n" + strings.Repeat("界", 30000) + "\n```"
	chunks := splitMessage(text, 40000)
	var body strings.Builder
	for _, chunk := range chunks {
		if len(chunk) > 40000 || !utf8.ValidString(chunk) || !strings.HasPrefix(chunk, "```go\n") || !strings.HasSuffix(chunk, "\n```") {
			t.Fatalf("invalid fenced chunk of %d bytes", len(chunk))
		}
		body.WriteString(strings.TrimSuffix(strings.TrimPrefix(chunk, "```go\n"), "\n```"))
	}
	if "```go\n"+body.String()+"\n```" != text {
		t.Fatal("lost code during split")
	}
}

func BenchmarkPachcaSplit(b *testing.B) {
	for _, n := range []int{20000, 100000} {
		text := strings.Repeat("я", n)
		b.Run(fmt.Sprint(len(text)), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				splitMessage(text, messageBytes)
			}
		})
	}
}

func TestSplitMessageLongFenceHeader(t *testing.T) {
	text := "```" + strings.Repeat("x", 500) + "\nbody\n```"
	chunks := splitMessage(text, 200)
	if len(chunks) > 4 || !strings.Contains(chunks[len(chunks)-1], "body") {
		t.Fatal("overlong fence header repeated")
	}
	for _, chunk := range chunks {
		if len(chunk) > 200 {
			t.Fatal("fence exceeds budget")
		}
	}
}

func TestSplitMessageMalformedUTF8(t *testing.T) {
	text := strings.Repeat("\x80", 201) + "end"
	got := strings.Join(splitMessage(text, 200), "")
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "end") {
		t.Fatal("invalid UTF-8 or lost suffix")
	}
}

func TestSplitMessageLiteralBackticks(t *testing.T) {
	text := "```go\n" + strings.Repeat("a", 39990) + "```\nnext\n```"
	for _, chunk := range splitMessage(text, 40000) {
		if _, open := openFence(chunk); open {
			t.Fatal("hard cut turned inline backticks into a fence")
		}
	}
}

func TestSenderRetryTrimmedPart(t *testing.T) {
	e := newTestEnv(t, pachcafake.Options{MaxContentRunes: 200}, nil)
	chat := e.fake.PersonalChat(5)
	s := e.bot.newSender(t.Context(), e.client, ChatTarget(chat), 0)
	want := strings.Repeat("x", 200)
	s.responseBuf.WriteString(want + strings.Repeat(" ", 100))
	s.Flush()
	if ms := e.fake.Messages(chat); len(ms) != 1 || ms[0].Content != want {
		t.Fatalf("want one trimmed answer, got %d messages", len(ms))
	}
}

func TestSenderByteLimit(t *testing.T) {
	for _, live := range []bool{false, true} {
		for _, capRunes := range []int{0, 10000} {
			t.Run(fmt.Sprintf("live=%t/limit=%d", live, capRunes), func(t *testing.T) {
				e := newTestEnv(t, pachcafake.Options{MaxContentRunes: capRunes}, nil)
				chat := e.fake.PersonalChat(5)
				s := e.bot.newSender(t.Context(), e.client, ChatTarget(chat), 0)
				text := strings.Repeat("я", 20001)
				s.responseBuf.WriteString(text)
				if live {
					s.stream()
					if s.liveID == 0 {
						t.Fatal("no preview")
					}
				}
				id := s.liveID
				s.Flush()
				ms := e.fake.Messages(chat)
				want := 2
				if capRunes > 0 {
					want = 3
				}
				if len(ms) != want || live && ms[0].ID != id {
					t.Fatalf("got %d messages, want %d with original preview ID if live", len(ms), want)
				}
				var got strings.Builder
				for _, m := range ms {
					if len(m.Content) > 40000 {
						t.Fatal("oversized message")
					}
					got.WriteString(m.Content)
				}
				if got.String() != text {
					t.Fatal("lost or reordered text")
				}
			})
		}
	}
}
