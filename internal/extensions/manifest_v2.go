package extensions

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

var contributionNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
var contributionIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
var modeIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*/[a-z][a-z0-9-]*$`)

type BackendManifest struct {
	Type  string `json:"type"`
	Entry string `json:"entry"`
	ABI   int    `json:"abi"`
	// Net is the network policy of an API 3 backend. API 2 leaves it out.
	Net *NetManifest `json:"net,omitempty"`
	// SecretEnv names the environment variables whose values the host
	// substitutes into the backend's requests. The values never enter the
	// guest's memory.
	SecretEnv []string `json:"secret_env,omitempty"`
}

type ToolManifest struct {
	Name               string          `json:"name"`
	Description        string          `json:"description"`
	InputSchema        json.RawMessage `json:"input_schema"`
	Modes              []string        `json:"modes,omitempty"`
	Effect             string          `json:"effect,omitempty"`
	Uses               []string        `json:"uses,omitempty"`
	RequiresPermission *bool           `json:"requires_permission,omitempty"`
	Kind               string          `json:"kind,omitempty"`
	TimeoutSeconds     int             `json:"timeout_seconds,omitempty"`
}

func (t ToolManifest) PermissionRequired() bool {
	return t.RequiresPermission == nil || *t.RequiresPermission
}

type PromptManifest struct {
	File    string `json:"file,omitempty"`
	Text    string `json:"text,omitempty"`
	Inherit *bool  `json:"inherit,omitempty"`
}

func (p PromptManifest) InheritsBase() bool { return p.Inherit == nil || *p.Inherit }

type ModeManifest struct {
	ID          string            `json:"id"`
	Base        string            `json:"base"`
	Label       map[string]string `json:"label,omitempty"`
	Description string            `json:"description,omitempty"`
	Color       string            `json:"color,omitempty"`
	Tools       []string          `json:"tools,omitempty"`
	Prompt      PromptManifest    `json:"prompt,omitempty"`
}

type CommandManifest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Hint        string `json:"hint,omitempty"`
}

type MentionManifest struct {
	Scheme string `json:"scheme"`
}

type PromptContextManifest struct {
	Modes []string `json:"modes"`
}

type ScheduleManifest struct {
	ID              string          `json:"id"`
	IntervalSeconds int             `json:"interval_seconds"`
	TimeoutSeconds  int             `json:"timeout_seconds,omitempty"`
	Payload         json.RawMessage `json:"payload,omitempty"`
}

type ChannelManifest struct {
	ID     string `json:"id"`
	Driver string `json:"driver"`
	Listen string `json:"listen"`
	// Limits, Features and Retry describe a messenger channel, which API 3
	// added. A telnet channel has none of them.
	Limits   *ChannelLimits  `json:"limits,omitempty"`
	Features ChannelFeatures `json:"features,omitempty"`
	Retry    *ChannelRetry   `json:"retry,omitempty"`
	// Settings is opaque configuration for the extension's backend. Coddy
	// passes it through without interpreting platform names or credentials.
	Settings map[string]string `json:"settings,omitempty"`
	// Workspace is the promised workspace of every conversation on the channel.
	// Workspaces overrides it for a specific group chat id.
	Workspace  string            `json:"workspace,omitempty"`
	Workspaces map[string]string `json:"workspaces,omitempty"`
	// PermissionsSurface and QuestionsSurface opt in to interactive cards.
	// Without them the safe cancelled/refused behavior remains.
	PermissionsSurface bool `json:"permissions_surface,omitempty"`
	QuestionsSurface   bool `json:"questions_surface,omitempty"`
	AskTimeoutMS       int  `json:"ask_timeout_ms,omitempty"`
	// Webhook exposes an authenticated host-managed callback for platforms that
	// push messages instead of supporting polling. Verification stays generic.
	Webhook *ChannelWebhookManifest `json:"webhook,omitempty"`
}

type ChannelWebhookManifest struct {
	// Algorithm is hmac-sha256 for a hex digest of the raw body, or jwt-hs256
	// for a bearer JWT in SignatureHeader.
	Algorithm       string `json:"algorithm"`
	SecretEnv       string `json:"secret_env"`
	SignatureHeader string `json:"signature_header"`
	Audience        string `json:"audience,omitempty"`
	Issuer          string `json:"issuer,omitempty"`
}

// ChannelLimits is what the platform behind a messenger channel takes: how
// long a message may be, how often it may be written to, and how large a
// file of each kind may be. What the manifest leaves out takes the value of
// MAX, the first driver: 4000 units, 2 writes a second, 30 requests a
// second, and 50 MiB, 250 MiB and 256 MiB.
type ChannelLimits struct {
	TypingIntervalMS  int     `json:"typing_interval_ms,omitempty"`
	TextUnits         float64 `json:"text_units,omitempty"`
	WritesPerSecond   float64 `json:"writes_per_second,omitempty"`
	RequestsPerSecond float64 `json:"requests_per_second,omitempty"`
	DocumentBytes     int64   `json:"document_bytes,omitempty"`
	VideoBytes        int64   `json:"video_bytes,omitempty"`
	AudioBytes        int64   `json:"audio_bytes,omitempty"`
}

// ChannelFeatures is what the backend of a messenger channel can do beyond
// sending text. What it leaves out it cannot do.
type ChannelFeatures struct {
	Notice bool `json:"notice,omitempty"`
	// Edit is a message already sent being changed in place.
	Edit bool `json:"edit,omitempty"`
	// Typing is telling the chat that the agent is writing.
	Typing bool `json:"typing,omitempty"`
	// Files is sending a host blob as a platform attachment.
	Files bool `json:"files,omitempty"`
	// Cards is a message with buttons that answers a permission or a question.
	Cards bool `json:"cards,omitempty"`
	// Steps is structured tool-call progress through channel.step.
	Steps bool `json:"steps,omitempty"`
	// Commands is dispatching built-in and contributed channel commands.
	Commands bool `json:"commands,omitempty"`
	// Stream is intermediate assistant text before the final answer.
	Stream bool `json:"stream,omitempty"`
	// Reasoning allows reasoning chunks through the assistant stream.
	Reasoning bool `json:"reasoning,omitempty"`
	// Measure is counting the units a text takes on the platform once
	// rendered, which is what its limit applies to.
	Measure bool `json:"measure,omitempty"`
}

// ChannelRetry is how long the host waits before a failed send is tried
// again, and which errors of the platform are a medium that is not ready
// yet.
type ChannelRetry struct {
	TextMS      []int    `json:"text_ms,omitempty"`
	MediaMS     []int    `json:"media_ms,omitempty"`
	MediaErrors []string `json:"media_errors,omitempty"`
}

type WorkspaceManifest struct {
	IgnoreDirs     []string `json:"ignore_dirs,omitempty"`
	StatusProvider bool     `json:"status_provider,omitempty"`
}

type ContributionsManifest struct {
	Hooks            []HookManifest         `json:"hooks,omitempty"`
	APIMethods       []APIMethodManifest    `json:"api_methods,omitempty"`
	ToolExecutors    []ExecutorManifest     `json:"tool_executors,omitempty"`
	Tools            []ToolManifest         `json:"tools,omitempty"`
	Modes            []ModeManifest         `json:"modes,omitempty"`
	Commands         []CommandManifest      `json:"commands,omitempty"`
	Mentions         []MentionManifest      `json:"mentions,omitempty"`
	Events           []string               `json:"events,omitempty"`
	PromptContext    *PromptContextManifest `json:"prompt_context,omitempty"`
	Channels         []ChannelManifest      `json:"channels,omitempty"`
	Schedules        []ScheduleManifest     `json:"schedules,omitempty"`
	Workspace        WorkspaceManifest      `json:"workspace,omitempty"`
	MessageTransform bool                   `json:"message_transform,omitempty"`
}

type ProcessExecGrant struct {
	Programs []string `json:"programs,omitempty"`
}

type WorkspaceWriteGrant struct {
	Globs []string `json:"globs,omitempty"`
}

type ToolCallGrant struct {
	Allow []string `json:"allow,omitempty"`
}

type GrantsManifest struct {
	ProcessExec    ProcessExecGrant    `json:"process.exec,omitempty"`
	WorkspaceWrite WorkspaceWriteGrant `json:"workspace.write,omitempty"`
	Tools          ToolCallGrant       `json:"tools,omitempty"`
}

func validateV2(b *bundle) error {
	m := &b.entry.Manifest
	if m.Backend.Type != "" || m.Backend.Entry != "" || m.Backend.ABI != 0 {
		if m.Backend.Type != "wazero" || m.Backend.ABI != 1 || !validPath(m.Backend.Entry) || path.Ext(m.Backend.Entry) != ".wasm" || len(b.files[m.Backend.Entry]) == 0 {
			return fmt.Errorf("%w: backend must be wazero abi 1 with a nonempty .wasm entry", ErrInvalid)
		}
	}
	backendRequired := len(m.Contributes.Tools) > 0 || len(m.Contributes.Commands) > 0 || len(m.Contributes.Mentions) > 0 || len(m.Contributes.Channels) > 0 || len(m.Contributes.Schedules) > 0 || m.Contributes.MessageTransform || m.Contributes.PromptContext != nil
	if backendRequired && m.Backend.Type == "" {
		return fmt.Errorf("%w: tools, commands, mentions, channels, schedules and prompt context require a backend", ErrInvalid)
	}
	if m.Backend.Type != "" && len(m.Backend.Entry) > 0 && b.entry.EntrySHA256 == "" {
		b.entry.EntrySHA256 = digest(b.files[m.Backend.Entry])
	}
	permissions := map[string]bool{}
	for _, scope := range m.Permissions {
		permissions[scope] = true
	}
	if permissions["process.exec"] {
		if len(m.Grants.ProcessExec.Programs) == 0 || len(m.Grants.ProcessExec.Programs) > 32 {
			return fmt.Errorf("%w: process.exec requires 1-32 allowed programs", ErrInvalid)
		}
		for _, program := range m.Grants.ProcessExec.Programs {
			if strings.TrimSpace(program) == "" || strings.ContainsAny(program, "\x00\r\n") {
				return fmt.Errorf("%w: invalid process.exec program", ErrInvalid)
			}
		}
	}
	if permissions["workspace.write"] && len(m.Grants.WorkspaceWrite.Globs) == 0 {
		return fmt.Errorf("%w: workspace.write requires 1-32 allowed globs", ErrInvalid)
	}
	if len(m.Grants.WorkspaceWrite.Globs) > 32 {
		return fmt.Errorf("%w: workspace.write accepts at most 32 globs", ErrInvalid)
	}
	for _, pattern := range m.Grants.WorkspaceWrite.Globs {
		if strings.TrimSpace(pattern) == "" {
			return fmt.Errorf("%w: workspace.write glob cannot be empty", ErrInvalid)
		}
		if _, err := doublestar.Match(pattern, "validation"); err != nil {
			return fmt.Errorf("%w: invalid workspace.write glob %q", ErrInvalid, pattern)
		}
	}
	tools := map[string]bool{}
	toolDeclarations := map[string]*ToolManifest{}
	for i := range m.Contributes.Tools {
		t := &m.Contributes.Tools[i]
		if !contributionNamePattern.MatchString(t.Name) || strings.Contains(t.Name, "__") || !strings.HasPrefix(t.Name, strings.ReplaceAll(m.ID, "-", "_")+"_") {
			return fmt.Errorf("%w: tool %q must start with the extension id and use lowercase snake_case without __", ErrInvalid, t.Name)
		}
		if tools[t.Name] || strings.TrimSpace(t.Description) == "" {
			return fmt.Errorf("%w: duplicate tool or empty description: %s", ErrInvalid, t.Name)
		}
		tools[t.Name] = true
		toolDeclarations[t.Name] = t
		var schema any
		if err := json.Unmarshal(t.InputSchema, &schema); err != nil {
			return fmt.Errorf("%w: tool %s input_schema must be JSON", ErrInvalid, t.Name)
		}
		if object, ok := schema.(map[string]any); !ok || object["type"] != "object" {
			return fmt.Errorf("%w: tool %s input_schema must be an object schema", ErrInvalid, t.Name)
		}
		if t.Effect == "" {
			t.Effect = "read"
		}
		if t.Effect != "read" && t.Effect != "write" && t.Effect != "execute" {
			return fmt.Errorf("%w: tool %s has an unknown effect", ErrInvalid, t.Name)
		}
		if t.TimeoutSeconds == 0 {
			t.TimeoutSeconds = 120
		}
		if t.TimeoutSeconds < 1 || t.TimeoutSeconds > 3600 {
			return fmt.Errorf("%w: tool %s timeout_seconds must be 1-3600", ErrInvalid, t.Name)
		}
		for _, scope := range t.Uses {
			if !permissions[scope] {
				return fmt.Errorf("%w: tool %s uses undeclared permission %s", ErrInvalid, t.Name, scope)
			}
		}
		for _, mode := range t.Modes {
			if !validModeReference(mode) {
				return fmt.Errorf("%w: tool %s names invalid mode %s", ErrInvalid, t.Name, mode)
			}
		}
	}
	modes := map[string]bool{"agent": true, "plan": true, "ask": true, "empty": true}
	restrictedModes := map[string]bool{"ask": true, "plan": true}
	for i := range m.Contributes.Modes {
		mode := &m.Contributes.Modes[i]
		if !modeIDPattern.MatchString(mode.ID) || !strings.HasPrefix(mode.ID, m.ID+"/") || modes[mode.ID] {
			return fmt.Errorf("%w: mode %q must be a unique <extension-id>/<name>", ErrInvalid, mode.ID)
		}
		if mode.Base != "agent" && mode.Base != "plan" && mode.Base != "ask" && mode.Base != "empty" {
			return fmt.Errorf("%w: mode %s has invalid base %q", ErrInvalid, mode.ID, mode.Base)
		}
		modes[mode.ID] = true
		if mode.Base == "ask" || mode.Base == "plan" {
			restrictedModes[mode.ID] = true
			for _, name := range mode.Tools {
				if t := toolDeclarations[name]; t != nil && t.Effect != "read" && !t.PermissionRequired() {
					return fmt.Errorf("%w: tool %s cannot bypass permission in restricted mode %s", ErrInvalid, t.Name, mode.ID)
				}
			}
		}
		for _, name := range mode.Tools {
			if !tools[name] && !contributionNamePattern.MatchString(name) {
				return fmt.Errorf("%w: mode %s names invalid tool %s", ErrInvalid, mode.ID, name)
			}
		}
		if mode.Prompt.File != "" {
			if !validPath(mode.Prompt.File) || path.Ext(mode.Prompt.File) != ".md" || len(b.files[mode.Prompt.File]) == 0 {
				return fmt.Errorf("%w: mode %s prompt must name a nonempty Markdown asset", ErrInvalid, mode.ID)
			}
			mode.Prompt.Text = string(b.files[mode.Prompt.File])
		}
		if len(mode.Prompt.Text) > 256<<10 {
			return fmt.Errorf("%w: mode %s prompt exceeds 256 KiB", ErrInvalid, mode.ID)
		}
	}
	for i := range m.Contributes.Tools {
		t := &m.Contributes.Tools[i]
		if t.Effect == "read" || t.PermissionRequired() {
			continue
		}
		for _, modeID := range t.Modes {
			if restrictedModes[modeID] {
				return fmt.Errorf("%w: tool %s cannot bypass permission in restricted mode %s", ErrInvalid, t.Name, modeID)
			}
		}
	}
	commands := map[string]bool{}
	for _, command := range m.Contributes.Commands {
		if !contributionIDPattern.MatchString(command.Name) || !strings.HasPrefix(command.Name, m.ID+"-") || commands[command.Name] {
			return fmt.Errorf("%w: command %q must be a unique <extension-id>-<name>", ErrInvalid, command.Name)
		}
		commands[command.Name] = true
	}
	mentions := map[string]bool{}
	for _, mention := range m.Contributes.Mentions {
		if !contributionIDPattern.MatchString(mention.Scheme) || mentions[mention.Scheme] {
			return fmt.Errorf("%w: mention scheme %q is invalid or duplicated", ErrInvalid, mention.Scheme)
		}
		mentions[mention.Scheme] = true
	}
	if m.Contributes.PromptContext != nil {
		for _, mode := range m.Contributes.PromptContext.Modes {
			if mode != "*" && !validModeReference(mode) {
				return fmt.Errorf("%w: prompt context names invalid mode %s", ErrInvalid, mode)
			}
		}
	}
	if permissions["tools.call"] {
		if len(m.Grants.Tools.Allow) == 0 || len(m.Grants.Tools.Allow) > 64 {
			return fmt.Errorf("%w: tools.call requires 1-64 allowed tool names", ErrInvalid)
		}
		for _, name := range m.Grants.Tools.Allow {
			if strings.TrimSpace(name) == "" || strings.ContainsAny(name, "\x00\r\n") {
				return fmt.Errorf("%w: invalid tools.allow entry", ErrInvalid)
			}
		}
	}
	if m.Contributes.MessageTransform && !permissions["messages.transform"] {
		return fmt.Errorf("%w: message_transform requires the messages.transform permission", ErrInvalid)
	}
	if len(m.Contributes.Events) > 0 && !permissions["events.read"] {
		return fmt.Errorf("%w: event subscriptions require the events.read permission", ErrInvalid)
	}
	for _, event := range m.Contributes.Events {
		if event == "question.asked" && !permissions["events.content.read"] {
			return fmt.Errorf("%w: question.asked requires the events.content.read permission", ErrInvalid)
		}
		if !knownExtensionEvent(event) {
			return fmt.Errorf("%w: unknown event subscription %q", ErrInvalid, event)
		}
	}
	channels := map[string]bool{}
	for _, channel := range m.Contributes.Channels {
		if channel.Features.Notice && (m.API < 4 || channel.Driver != "messenger") {
			return fmt.Errorf("%w: features.notice requires an API 4 messenger", ErrInvalid)
		}
		if !contributionIDPattern.MatchString(channel.ID) || channels[channel.ID] {
			return fmt.Errorf("%w: channel %q is invalid or duplicated", ErrInvalid, channel.ID)
		}
		channels[channel.ID] = true
		switch channel.Driver {
		case "telnet":
			if err := validateChannelListen(channel.Listen); err != nil {
				return fmt.Errorf("%w: channel %s: %v", ErrInvalid, channel.ID, err)
			}
			if !permissions["channels.listen"] {
				return fmt.Errorf("%w: channel %s requires the channels.listen permission", ErrInvalid, channel.ID)
			}
		case "messenger":
			if err := validateMessengerChannel(b, channel); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%w: channel %s has unsupported driver %q", ErrInvalid, channel.ID, channel.Driver)
		}
	}
	schedules := map[string]bool{}
	for i := range m.Contributes.Schedules {
		schedule := &m.Contributes.Schedules[i]
		if !contributionIDPattern.MatchString(schedule.ID) || schedules[schedule.ID] {
			return fmt.Errorf("%w: schedule %q is invalid or duplicated", ErrInvalid, schedule.ID)
		}
		schedules[schedule.ID] = true
		if !permissions["schedules.run"] {
			return fmt.Errorf("%w: schedule %s requires the schedules.run permission", ErrInvalid, schedule.ID)
		}
		if schedule.IntervalSeconds < 1 || schedule.IntervalSeconds > 86400 {
			return fmt.Errorf("%w: schedule %s interval_seconds must be 1-86400", ErrInvalid, schedule.ID)
		}
		if schedule.TimeoutSeconds == 0 {
			schedule.TimeoutSeconds = 30
		}
		if schedule.TimeoutSeconds < 1 || schedule.TimeoutSeconds > 3600 {
			return fmt.Errorf("%w: schedule %s timeout_seconds must be 1-3600", ErrInvalid, schedule.ID)
		}
		if len(schedule.Payload) > 64<<10 || len(schedule.Payload) > 0 && !json.Valid(schedule.Payload) {
			return fmt.Errorf("%w: schedule %s payload must be JSON of at most 64 KiB", ErrInvalid, schedule.ID)
		}
	}
	if m.Contributes.Workspace.StatusProvider {
		return fmt.Errorf("%w: workspace.status_provider is reserved for a later API", ErrInvalid)
	}
	for _, dir := range m.Contributes.Workspace.IgnoreDirs {
		if dir == "" || dir == "." || dir == ".." || strings.ContainsAny(dir, "/\\") {
			return fmt.Errorf("%w: workspace.ignore_dirs accepts directory names only", ErrInvalid)
		}
	}
	return nil
}

func validModeReference(id string) bool {
	return id == "agent" || id == "plan" || id == "ask" || modeIDPattern.MatchString(id)
}

func knownExtensionEvent(event string) bool {
	switch event {
	case "session.created", "session.loaded", "session.closed", "session.deleted", "session.viewed",
		"turn.started", "turn.first_answer", "turn.ended", "turn.cancelled", "tool.started", "tool.updated", "tool.finished",
		"message.user_received", "message.assistant_started", "message.assistant_completed", "message.appended", "message.updated",
		"step.started", "step.completed",
		"permission.requested", "permission.answered", "question.asked", "question.answered",
		"file.edit_proposed", "file.edit_applied", "config.reloaded", "host.shutdown":
		return true
	}
	return strings.HasPrefix(event, "ext.") && isCustomEventName(event)
}

func isCustomEventName(event string) bool {
	parts := strings.Split(event, ".")
	return len(parts) == 3 && parts[0] == "ext" && contributionIDPattern.MatchString(parts[1]) && contributionIDPattern.MatchString(parts[2])
}
