package session

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
	"github.com/EvilFreelancer/coddy-agent/internal/mention"
)

func extensionMentionProviders(home, scheme string) []EntryProvider {
	providers := []EntryProvider{}
	if home == "" {
		return providers
	}
	entries, err := extensions.NewStore(home).List()
	if err != nil {
		return providers
	}
	for _, entry := range entries {
		if !entry.Enabled || entry.API != 2 || entry.Backend.Type == "" {
			continue
		}
		for _, declaration := range entry.Contributes.Mentions {
			if scheme == "" || declaration.Scheme == scheme {
				providers = append(providers, EntryProvider{Entry: entry, Scheme: declaration.Scheme})
			}
		}
	}
	return providers
}

type EntryProvider struct {
	Entry  extensions.Entry
	Scheme string
}

func invokeMentionProvider(ctx context.Context, provider EntryProvider, home string, session extensions.SessionContext, operation string, payload any) (json.RawMessage, error) {
	runtime, err := extensions.RuntimeForHome(home)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return runtime.InvokeSession(callCtx, provider.Entry, operation, session, payload, &extensions.LocalHost{Home: home, CWD: session.CWD})
}

func (r *mentionResolver) resolveExtensionMention(tok mention.Token, typed string) (*acp.Resource, bool) {
	if r.cfg == nil {
		return nil, false
	}
	providers := extensionMentionProviders(r.cfg.Paths.Home, string(tok.Scheme))
	if len(providers) == 0 {
		return nil, false
	}
	key := "extension|" + string(tok.Scheme) + "|" + tok.Ref
	if !r.claim(key) {
		return nil, false
	}
	if r.dry {
		return &acp.Resource{URI: "extension:" + string(tok.Scheme) + ":" + tok.Ref, Mention: &acp.ResourceMention{Kind: "extension", Typed: typed}}, true
	}
	response, err := invokeMentionProvider(r.ctx, providers[0], r.cfg.Paths.Home, extensions.SessionContext{ID: r.sessionID, CWD: r.cwd}, "mention.resolve", map[string]any{
		"scheme": tok.Scheme, "value": tok.Ref, "typed": typed,
	})
	if err != nil {
		return nil, false
	}
	var result struct {
		Text  string `json:"text"`
		Label string `json:"label,omitempty"`
	}
	if err := json.Unmarshal(response, &result); err != nil || len(result.Text) > 64<<10 {
		return nil, false
	}
	if strings.TrimSpace(result.Text) == "" {
		return nil, false
	}
	return &acp.Resource{
		URI:      "extension:" + string(tok.Scheme) + ":" + tok.Ref,
		MimeType: "text/plain; charset=utf-8",
		Text:     result.Text,
		Mention:  &acp.ResourceMention{Kind: "extension", Typed: typed},
	}, true
}

func (m *Manager) extensionMentionCandidates(ctx context.Context, st *State, cwd, scheme, query string, limit int) []MentionCandidate {
	home := ""
	if cfg := m.Cfg(); cfg != nil {
		home = cfg.Paths.Home
	}
	providers := extensionMentionProviders(home, scheme)
	if len(providers) == 0 {
		return nil
	}
	session := extensions.SessionContext{CWD: cwd}
	if st != nil {
		session.ID = st.GetID()
		session.CWD = st.GetCWD()
	}
	response, err := invokeMentionProvider(ctx, providers[0], home, session, "mention.search", map[string]any{"scheme": scheme, "query": query, "limit": limit})
	if err != nil {
		return nil
	}
	var result struct {
		Items []MentionCandidate `json:"items"`
	}
	if err := json.Unmarshal(response, &result); err != nil {
		return nil
	}
	items := []MentionCandidate{}
	for _, item := range result.Items {
		if !strings.HasPrefix(item.Insert, "@"+scheme+":") || strings.TrimSpace(item.Label) == "" {
			continue
		}
		item.Kind = MentionKindScheme
		items = append(items, item)
		if len(items) == limit {
			break
		}
	}
	return items
}

func extensionMentionHints(home, query string) []MentionCandidate {
	providers := extensionMentionProviders(home, "")
	var out []MentionCandidate
	seen := map[string]bool{}
	for _, provider := range providers {
		if seen[provider.Scheme] || !strings.HasPrefix(provider.Scheme, strings.ToLower(query)) {
			continue
		}
		seen[provider.Scheme] = true
		out = append(out, MentionCandidate{Kind: MentionKindScheme, Insert: "@" + provider.Scheme + ":", Label: provider.Scheme + ":", Detail: fmt.Sprintf("provided by %s", provider.Entry.ID), Continue: true})
	}
	return out
}
