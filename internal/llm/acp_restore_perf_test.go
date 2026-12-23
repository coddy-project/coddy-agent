package llm

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkACPResumeWire(b *testing.B) {
	history := make([]Message, 0, 61)
	for range 30 {
		history = append(history, u(strings.Repeat("prior request ", 72)), Message{Role: RoleAssistant, Content: strings.Repeat("prior response ", 96)})
	}
	history = append(history, u("next request"))
	for _, tc := range []struct {
		name   string
		plan   acpPromptPlan
		digest bool
	}{
		{"before_full_replay", acpPromptPlan{send: history, fresh: true}, false},
		{"after_resume", acpPromptPlan{send: history[len(history)-1:]}, true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			var size int
			for b.Loop() {
				if tc.digest {
					if _, err := identifyACPHistory(history, len(history)-2); err != nil {
						b.Fatal(err)
					}
				}
				wire, err := json.Marshal(acpSDKBlocks(acpPromptBlocks(tc.plan, nil, false)))
				if err != nil {
					b.Fatal(err)
				}
				size = len(wire)
			}
			b.ReportMetric(float64(size), "prompt-bytes")
		})
	}
}

func BenchmarkACPJournalWrites(b *testing.B) {
	path := filepath.Join(b.TempDir(), acpJournalFile)
	pending := &acpJournal{Version: acpJournalVersion, Owner: acpPersistDigest("owner"), CoddyID: acpPersistDigest("coddy"),
		History: acpPersistDigest("history"), LastUser: acpPersistDigest("user"), Defaults: acpPersistDigest("defaults"),
		Binding: acpPersistDigest("binding"), Transport: acpPersistDigest("transport"), SessionID: "peer-session"}
	completed := *pending
	completed.Reply = acpJournalReply("response")
	b.ReportAllocs()
	for b.Loop() {
		if err := writeACPJournal(path, pending); err != nil {
			b.Fatal(err)
		}
		if err := writeACPJournal(path, &completed); err != nil {
			b.Fatal(err)
		}
	}
}
