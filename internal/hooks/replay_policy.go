package hooks

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
)

// ReplayPolicy describes declared execution hooks, not their future decisions.
// It grants no permissions and must not be used by the executor as a receipt.
type ReplayPolicy struct {
	Fingerprint  string
	readMatchers []string
}

// MayInterceptTool reports whether a synchronous handler can affect this tool.
func (p ReplayPolicy) MayInterceptTool(name string) bool {
	for _, matcher := range p.readMatchers {
		if MatchTool(matcher, name) {
			return true
		}
	}
	return false
}

// ReplayPolicy fingerprints the runner's admitted declarations without running
// them. Use parsed handlers so formatting-only edits do not restart replay.
func (r *Runner) ReplayPolicy() (ReplayPolicy, bool) {
	if r == nil {
		return ReplayPolicy{}, true
	}
	type sourcePolicy struct {
		Scope             Scope
		Identity, Scripts string
		Events            map[string][]Group
	}
	var snapshot struct {
		TimeoutSeconds, MaxOutputChars int
		Sources                        []sourcePolicy
	}
	snapshot.TimeoutSeconds, snapshot.MaxOutputChars = r.TimeoutSeconds, r.MaxOutputChars
	var policy ReplayPolicy
	for _, src := range r.Sources {
		if src == nil || src.Trust == TrustNeedsApproval || src.withdrawn.Load() {
			continue
		}
		if !src.Runnable() || src.Digest == "" {
			return ReplayPolicy{}, false
		}
		identity := CanonicalWorkspace(src.Path)
		var scriptIdentity string
		switch src.Scope {
		case ScopeProject:
			if src.Display == "" || filepath.IsAbs(src.Display) || src.cwd == "" {
				return ReplayPolicy{}, false
			}
			identity = src.Display
			scripts := declaredScriptStates(src.Definition, src.cwd)
			// Only the executor can withdraw a source. It may see the
			// approved script restored before the next dispatch.
			if src.data != nil && digestWithScriptStates(src.data, scripts) != src.Digest {
				return ReplayPolicy{}, false
			}
			if len(scripts) != 0 {
				scriptIdentity = digestWithScriptStates(nil, scripts)
			}
		case ScopeUser:
			// User hooks bind to their loaded declaration, not arbitrary
			// programs or files outside the project trust boundary.
			if src.Path == "" || !filepath.IsAbs(identity) {
				return ReplayPolicy{}, false
			}
		default:
			return ReplayPolicy{}, false
		}
		entry := sourcePolicy{Scope: src.Scope, Identity: identity, Scripts: scriptIdentity, Events: make(map[string][]Group)}
		for _, event := range []string{EventPreToolUse, EventPrePermissionDecision, EventPostPermissionDecision, EventToolExecute, EventPostToolUse, EventPostToolUseFailure, EventSubagentStart} {
			for _, group := range src.Definition.Events[event] {
				effective := Group{Matcher: replayMatcherKey(group.Matcher)}
				intercepts := false
				for _, h := range group.Handlers {
					if h.Unsupported == "" {
						effective.Handlers = append(effective.Handlers, h)
						intercepts = intercepts || !h.Async
					}
				}
				if len(effective.Handlers) != 0 {
					entry.Events[event] = append(entry.Events[event], effective)
				}
				if intercepts && (event == EventPreToolUse || isPermissionDecision(event) || event == EventToolExecute || event == EventPostToolUse) {
					policy.readMatchers = append(policy.readMatchers, group.Matcher)
				}
			}
		}
		if len(entry.Events) != 0 {
			snapshot.Sources = append(snapshot.Sources, entry)
		}
	}
	if len(snapshot.Sources) != 0 {
		data, err := json.Marshal(snapshot)
		if err != nil {
			return ReplayPolicy{}, false
		}
		sum := sha256.Sum256(data)
		policy.Fingerprint = hex.EncodeToString(sum[:])
	}
	return policy, true
}
