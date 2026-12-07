package session

import (
	"archive/zip"
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func TestExtensionMentionSearchAndResolve(t *testing.T) {
	home := t.TempDir()
	wasm, err := os.ReadFile(filepath.Join("..", "extensions", "testdata", "mention.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"api":2,"id":"ide","name":"IDE","version":"1","backend":{"type":"wazero","entry":"backend.wasm","abi":1},"contributes":{"mentions":[{"scheme":"terminal"}]}}`
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for name, body := range map[string]string{"manifest.json": manifest, "backend.wasm": string(wasm)} {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	store := extensions.NewStore(home)
	row, err := store.Install(archive.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(row.ID, row.SHA256, true); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	manager := NewManager(&config.Config{Paths: config.Paths{Home: home}}, nil, nil, slog.New(slog.DiscardHandler), cwd, nil)
	completions, err := manager.SearchMentions(context.Background(), MentionSearch{CWD: cwd, Query: "terminal:build"})
	if err != nil || len(completions.Items) != 1 || completions.Items[0].Insert != "@terminal:build" {
		t.Fatalf("completions: %+v, %v", completions, err)
	}
	state := &State{ID: "sess_terminal", CWD: cwd}
	blocks := manager.ResolvePromptMentions(context.Background(), state, []acp.ContentBlock{{Type: acp.ContentTypeText, Text: "inspect @terminal:build"}}, MentionScope{})
	if len(blocks) != 2 || blocks[1].Resource == nil || blocks[1].Resource.Text != "terminal output" {
		t.Fatalf("resolved blocks: %+v", blocks)
	}
}
