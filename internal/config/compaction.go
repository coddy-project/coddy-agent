package config

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Defaults for the compaction section when YAML omits values.
const (
	// CompactionDefaultThresholdPercent triggers auto-compaction when the estimated
	// context reaches this percent of the model's context window.
	CompactionDefaultThresholdPercent = 95
	// CompactionDefaultKeepRecentTurns is how many recent user turns stay verbatim.
	CompactionDefaultKeepRecentTurns = 2
)

// Defaults for the compaction.result_eviction subsection.
const (
	// ResultEvictionDefaultKeepRecent is how many most recent evictable read and
	// grep results (read pages, grep dumps) stay intact as a working window.
	// 2, not 1: a window of 1 cannot hold a read plus a grep at the same time, so
	// a model comparing the two keeps re-fetching whichever the other just evicted
	// (the loop guard does not catch it, because alternating calls are not
	// identical). 2 keeps the common working pair live for one extra result.
	ResultEvictionDefaultKeepRecent = 2
	// ResultEvictionDefaultMinResultBytes is the size at or below which a tool
	// result is never evicted (too small to be worth a placeholder).
	ResultEvictionDefaultMinResultBytes = 2000
	// ResultEvictionDefaultStartPercent delays age eviction to preserve the
	// provider's cached prefix while the working window has room.
	ResultEvictionDefaultStartPercent = 50
)

// Compaction is the YAML compaction section (key compaction): summarizing older
// conversation history so long sessions keep fitting the model context window.
type Compaction struct {
	// Enabled toggles compaction (the manual command and the automatic trigger).
	// A nil pointer means the default (true).
	Enabled *bool `yaml:"enable"`
	// AutoEnabled controls automatic folds and overflow recovery, not manual compaction.
	AutoEnabled *bool `yaml:"auto_enable"`
	// ThresholdPercent fires auto-compaction when the estimated context usage
	// reaches this percent of the effective model's context window (default
	// 95, valid 1..100): its max_context_tokens, else the window its
	// provider's model listing reports, else DefaultContextWindowTokens.
	ThresholdPercent int `yaml:"threshold_percent"`
	// KeepRecentTurns is how many most recent user turns (each with the agent
	// replies and tool activity after it) stay verbatim; only history before
	// that boundary is summarized. A nil pointer means the default (2); an
	// explicit 0 summarizes the whole window. When the window holds no more
	// user turns than this, a compaction keeps fewer: the automatic trigger
	// down to the prompt being answered, the manual command down to none.
	KeepRecentTurns *int `yaml:"keep_recent_turns"`
	// Model optionally selects the models[].model used for the summarization
	// call. Empty means the session's effective model.
	Model string `yaml:"model"`
	// Instructions are optional standing preferences for summaries.
	Instructions string `yaml:"instructions"`
	// FallbackModels are the models[].model ids tried, in order, when the
	// summarizer above them fails. A compaction is what a session out of room
	// has left, so one unreachable or overloaded model must not be the end of
	// it; the session's own model is always the last resort, whether or not it
	// is listed here (issue #247).
	FallbackModels []string `yaml:"fallback_models"`
	// ResultEviction prunes old tool results from the LLM projection only.
	// The persisted transcript is never rewritten.
	ResultEviction ResultEviction `yaml:"result_eviction"`
}

// ResultEviction is the YAML compaction.result_eviction section: collapsing
// superseded tool results to short placeholders when building the LLM request,
// so paging a large file, a wide search or a fan-out of directory listings cannot
// pin dead lines in every later turn. Unmarked read and grep results go by a
// window of results (KeepRecent); listings use a separate fixed step window.
// CommandPreview applies only to new command results.
type ResultEviction struct {
	// Enabled toggles the projection. A nil pointer means the default (true).
	Enabled *bool `yaml:"enable"`
	// CommandPreview opts new eligible command output into a recoverable preview.
	CommandPreview bool `yaml:"command_preview"`
	// RestoreOnCompaction opts into recovery in eligible summarization requests.
	RestoreOnCompaction bool `yaml:"restore_on_compaction"`
	// KeepRecent is how many most recent evictable read and grep results stay
	// intact as a working window. A nil pointer means the default (2); 0 keeps
	// none. Listings and command results do not count toward it.
	KeepRecent *int `yaml:"keep_recent"`
	// MinResultBytes is the size at or below which a result is never evicted.
	// A nil pointer means the default (2000); 0 removes this threshold, but
	// run_command results still have a separate 8192-byte minimum.
	MinResultBytes *int `yaml:"min_result_bytes"`
	// StartPercent gates age eviction (default 50, valid 0..100; 0 disables
	// the gate). Reads and greps use the sending transport's configured window,
	// or evict eagerly when it is unknown or the transport can fall back.
	// Below the threshold, a matching recorded mutation collapses an eligible
	// result only when both sides have recorded paths. Listings use the ordinary
	// resolved window; command previews are independent of this threshold.
	StartPercent *int `yaml:"start_percent"`
}

// IsEnabled reports whether result eviction is active. Defaults to true when unset.
func (r *ResultEviction) IsEnabled() bool {
	return r.Enabled == nil || *r.Enabled
}

// EffectiveKeepRecent returns keep_recent with the default applied.
func (r *ResultEviction) EffectiveKeepRecent() int {
	if r.KeepRecent == nil {
		return ResultEvictionDefaultKeepRecent
	}
	return *r.KeepRecent
}

// EffectiveMinResultBytes returns min_result_bytes with the default applied.
func (r *ResultEviction) EffectiveMinResultBytes() int {
	if r.MinResultBytes == nil {
		return ResultEvictionDefaultMinResultBytes
	}
	return *r.MinResultBytes
}

// EffectiveStartPercent returns start_percent with the default applied.
func (r *ResultEviction) EffectiveStartPercent() int {
	if r.StartPercent == nil {
		return ResultEvictionDefaultStartPercent
	}
	return *r.StartPercent
}

// Validate checks bounds on explicitly set fields.
func (r *ResultEviction) Validate() error {
	if r.KeepRecent != nil && *r.KeepRecent < 0 {
		return fmt.Errorf("compaction.result_eviction.keep_recent: must be >= 0")
	}
	if r.MinResultBytes != nil && *r.MinResultBytes < 0 {
		return fmt.Errorf("compaction.result_eviction.min_result_bytes: must be >= 0")
	}
	if r.StartPercent != nil && (*r.StartPercent < 0 || *r.StartPercent > 100) {
		return fmt.Errorf("compaction.result_eviction.start_percent: must be between 0 and 100")
	}
	return nil
}

// IsEnabled reports whether compaction is active. Defaults to true when unset.
func (c *Compaction) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// IsAutoEnabled reports whether the automatic trigger may run.
func (c *Compaction) IsAutoEnabled() bool {
	return c.IsEnabled() && (c.AutoEnabled == nil || *c.AutoEnabled)
}

// EffectiveThresholdPercent returns threshold_percent with the default applied
// (covers configs constructed without ApplyDefaults).
func (c *Compaction) EffectiveThresholdPercent() int {
	if c.ThresholdPercent <= 0 {
		return CompactionDefaultThresholdPercent
	}
	return c.ThresholdPercent
}

// EffectiveKeepRecentTurns returns keep_recent_turns with the default applied.
func (c *Compaction) EffectiveKeepRecentTurns() int {
	if c.KeepRecentTurns == nil {
		return CompactionDefaultKeepRecentTurns
	}
	return *c.KeepRecentTurns
}

// Normalize trims string fields in place.
func (c *Compaction) Normalize() {
	c.Model = strings.TrimSpace(c.Model)
}

// ApplyDefaults sets ThresholdPercent when it is zero.
func (c *Compaction) ApplyDefaults() {
	if c.ThresholdPercent == 0 {
		c.ThresholdPercent = CompactionDefaultThresholdPercent
	}
}

// Validate checks bounds after defaults.
func (c *Compaction) Validate() error {
	if utf8.RuneCountInString(c.Instructions) > 1024 {
		return fmt.Errorf("compaction.instructions: must be at most 1024 Unicode codepoints")
	}
	if c.ThresholdPercent < 1 || c.ThresholdPercent > 100 {
		return fmt.Errorf("compaction.threshold_percent: must be within 1..100")
	}
	if c.KeepRecentTurns != nil && *c.KeepRecentTurns < 0 {
		return fmt.Errorf("compaction.keep_recent_turns: must be >= 0")
	}
	if err := c.ResultEviction.Validate(); err != nil {
		return err
	}
	return nil
}
