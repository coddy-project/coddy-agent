//go:build http

package httpserver

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/skills"
)

const describeMaxTokens = session.DescribeMaxTokens

// describeProvider names the conversation with the model the chat itself talks
// to, so a first message is titled by the model its operator chose. Choosing
// from the configuration alone (providerFactory) takes the first model of the
// list, and that one's credential is the least likely to have been refreshed:
// one dead token used to leave every new conversation unlabelled, with no title
// and no tags, while the chats went on working on their own models.
//
// The default answers for a request that names no session, and for a session
// whose model cannot be built: naming a chat is a convenience, so it costs
// another try rather than the label.
func (s *Server) describeProvider(r *http.Request, requestedModel, text string) (llm.Provider, error) {
	cfg := s.activeCfg()
	if cfg == nil {
		return nil, fmt.Errorf("config unavailable")
	}
	model := session.DescribeRequestedModel(cfg, requestedModel, text)
	if cfg.ModelRunsACPAgent(model) {
		model = cfg.FirstNonACPModelID()
	}
	if model != "" {
		maxTok := session.DescribeTokenLimit(cfg, model)
		if p, err := s.makeLLMFromYAML(cfg, model, llm.RequestOptions{MaxTokens: &maxTok}); err == nil {
			return p, nil
		} else {
			s.log.Debug("describe requested model", "model", model, "error", err)
		}
	}
	if p, ok := s.describeSessionProvider(r, cfg); ok {
		return p, nil
	}
	return s.providerFactory(cfg)
}

// describeSessionProvider builds the provider of the session named by the
// request's header, reporting whether one was usable. An acp agent answers
// inside a session only and would take the naming request for a task, so such
// a model borrows one of another type the way the default does.
func (s *Server) describeSessionProvider(r *http.Request, cfg *config.Config) (llm.Provider, bool) {
	sessionID := strings.TrimSpace(r.Header.Get("X-Coddy-Session-ID"))
	if sessionID == "" || s.mgr == nil {
		return nil, false
	}
	if err := session.ValidateFolderSessionID(sessionID); err != nil {
		return nil, false
	}
	st := s.mgr.SessionByID(sessionID)
	if st == nil {
		return nil, false
	}
	modelID := effectiveYAMLModel(cfg, st)
	if modelID == "" {
		return nil, false
	}
	if cfg.ModelRunsACPAgent(modelID) {
		if modelID = cfg.FirstNonACPModelID(); modelID == "" {
			return nil, false
		}
	}
	// A name and its tags are one short line: the same cap the default path
	// sends, so neither route lets the model write an essay for a title.
	maxTok := session.DescribeTokenLimit(cfg, modelID)
	provider, err := s.makeLLMFromYAML(cfg, modelID, llm.RequestOptions{MaxTokens: &maxTok})
	if err != nil {
		// A model the session selected but the configuration no longer
		// holds: the default gets the turn rather than the chat going
		// unlabelled, and the journal says which model was asked for.
		s.log.Debug("describe session model", "session", sessionID, "model", modelID, "error", err)
		return nil, false
	}
	return provider, true
}

// describeWorkspace names the folder whose commands a describe call reads: the
// session the header names when the server holds it, else the folder the cwd
// query names (a new chat's pick, before its session exists on the server),
// else the server's default. Unlike a listing it never refuses: the commands
// only help the model name the chat, and a folder the server cannot use is no
// reason to leave the chat unnamed.
func (s *Server) describeWorkspace(r *http.Request) string {
	if sid := strings.TrimSpace(r.Header.Get("X-Coddy-Session-ID")); sid != "" && s.mgr != nil {
		if session.ValidateFolderSessionID(sid) == nil {
			if st := s.mgr.SessionByID(sid); st != nil {
				if abs, err := filepath.Abs(st.GetCWD()); err == nil {
					return abs
				}
			}
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("cwd")); raw != "" && filepath.IsAbs(raw) {
		// Clean only normalises the spelling; the folder is read for its skill
		// catalog, the same reach /coddy/slash-commands has.
		abs := filepath.Clean(raw)                             // nosemgrep: go.lang.security.filepath-clean-misuse.filepath-clean-misuse
		if fi, err := os.Stat(abs); err == nil && fi.IsDir() { //nolint:gosec // G703: the cwd query names any folder on purpose, read for its skill catalog as /coddy/slash-commands reads it
			return abs
		}
	}
	cwd, err := session.EffectiveSessionCWD("", s.defaultCWD)
	if err != nil {
		return ""
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return ""
	}
	return abs
}

func (s *Server) describeSkillCatalog(r *http.Request) []skills.SkillSummary {
	cwd := s.describeWorkspace(r)
	if cwd == "" {
		return nil
	}
	sums, err := s.listSkillSummariesCached(cwd)
	if err != nil {
		s.log.Debug("describe skill catalog", "cwd", cwd, "error", err)
	}
	return sums
}
