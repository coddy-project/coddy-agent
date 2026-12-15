package session

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// consoleFilingWorkers owns naming calls independently of the prompt that
// started them. Closing the manager cancels and drains these calls.
type consoleFilingWorkers struct {
	mu     sync.Mutex
	closed bool
	cancel context.CancelFunc
	ctx    context.Context
	wg     sync.WaitGroup
	// describe is a test seam; production always uses DescribeFirstPrompt.
	describe func(context.Context, *config.Config, string, string, string) (string, []string, error)
}

const consoleFilingTimeout = 30 * time.Second

func filingHasNonTextContent(blocks []acp.ContentBlock) bool {
	for _, block := range blocks {
		if block.Type != acp.ContentTypeText && block.Type != "text" {
			return true
		}
	}
	return false
}

func (m *Manager) startConsoleFiling(st *State, text string, enabled bool) {
	st.mu.Lock()
	if !st.filingFresh {
		st.mu.Unlock()
		return
	}
	st.filingFresh = false
	if CountUserTurns(st.Messages) != 0 {
		st.mu.Unlock()
		return
	}
	// An explicit edit, including an explicit clear, owns that field.
	titleRev, tagsRev := st.filingTitleRev, st.filingTagsRev
	wantTitle := titleRev == 0 && strings.TrimSpace(st.TitlePinned) == ""
	wantTags := tagsRev == 0 && len(st.Tags) == 0
	st.mu.Unlock()
	if !enabled || text == "" || (!wantTitle && !wantTags) {
		return
	}
	cfg := m.activeCfg()
	model, cwd := st.EffectiveModelID(cfg), st.GetCWD()
	if model == "" || cfg.ModelRunsACPAgent(model) {
		return
	}
	w := &m.consoleFiling
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	if w.ctx == nil {
		w.ctx, w.cancel = context.WithCancel(context.Background())
	}
	ctx, cancel := context.WithTimeout(w.ctx, consoleFilingTimeout)
	st.mu.Lock()
	if st.mcpClosed {
		st.mu.Unlock()
		cancel()
		w.mu.Unlock()
		return
	}
	st.filingCancel = cancel
	st.mu.Unlock()
	describe := w.describe
	if describe == nil {
		describe = DescribeFirstPrompt
	}
	w.wg.Add(1)
	w.mu.Unlock()
	go func() {
		defer w.wg.Done()
		defer cancel()
		title, tags, err := describe(ctx, cfg, model, cwd, text)
		st.mu.Lock()
		st.filingCancel = nil
		if err != nil || ctx.Err() != nil || st.mcpClosed {
			st.mu.Unlock()
			if err != nil && ctx.Err() == nil {
				m.log.Debug("console session description unavailable", "session", st.ID, "error", err)
			}
			return
		}
		changedTitle, changedTags := false, false
		if wantTitle && st.filingTitleRev == titleRev && strings.TrimSpace(st.TitlePinned) == "" {
			if title = strings.TrimSpace(title); title != "" {
				st.TitlePinned = title
				st.titlePinnedGenerated = false
				st.filingPendingTitle = true
				st.filingPendingTitleRev = titleRev
				changedTitle = true
			}
		}
		if wantTags && st.filingTagsRev == tagsRev && len(st.Tags) == 0 {
			if tags = NormalizeTags(tags); len(tags) > 0 {
				st.Tags = tags
				st.filingPendingTags = true
				st.filingPendingTagsRev = tagsRev
				changedTags = true
			}
		}
		st.mu.Unlock()
		if changedTitle || changedTags {
			st.touchPersist()
		}
		if changedTitle {
			st.notifyTitleIfChanged()
		}
	}()
}

// reconcileConsoleFiling runs under the bundle write lock. A different
// process may have filed this session while the model was answering. A foreign
// metadata write wins even if it cleared a field back to empty.
func (s *State) reconcileConsoleFiling(disk SessionMeta, exists bool, stamp diskStamp) {
	s.mu.Lock()
	defer s.mu.Unlock()
	foreignWrite := s.diskMeta.set && !s.diskMeta.sameMetaFile(stamp)
	if s.filingPendingTitle {
		if exists && s.filingTitleRev == s.filingPendingTitleRev && (foreignWrite || strings.TrimSpace(disk.TitlePinned) != "") {
			s.TitlePinned = strings.TrimSpace(disk.TitlePinned)
			s.titlePinnedGenerated = disk.TitlePinnedGenerated
			s.filingTitleRev++
		}
		s.filingPendingTitle = false
	}
	if s.filingPendingTags {
		if exists && s.filingTagsRev == s.filingPendingTagsRev && (foreignWrite || len(disk.Tags) > 0) {
			s.Tags = NormalizeTags(disk.Tags)
			s.filingTagsRev++
		}
		s.filingPendingTags = false
	}
}

func (w *consoleFilingWorkers) close() {
	w.mu.Lock()
	w.closed = true
	if w.cancel != nil {
		w.cancel()
	}
	w.mu.Unlock()
	// Providers normally return as soon as their context is canceled. Bound
	// shutdown even if a transport fails to do so; a late result sees ctx.Err.
	done := make(chan struct{})
	go func() { w.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}
