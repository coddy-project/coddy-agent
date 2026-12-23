package config

func boolPtr(v bool) *bool { return &v }

func intPtr(v int) *int { return &v }

// SchemaExampleConfigJSON returns representative defaults for JSON Schema "default"
// and UI placeholders. It is not loaded as a real config; values mirror applyDefaults
// and field semantics where possible.
//
// Each value is the placeholder of its own field, not part of a coherent row:
// attachNodeDefaults walks the tree and attaches a "default" per property. So
// the temperature here is what a new models[] row offers for temperature
// whatever model it names - including a reasoning id such as the one below,
// which would not send it (see the reasoning branch in internal/llm/openai.go).
func SchemaExampleConfigJSON() *ConfigJSON {
	return &ConfigJSON{
		ComputerUse: DefaultComputerUseConfig(),
		Providers: []ProviderJSON{
			{Name: "openai", Type: "openai", APIBase: "", APIKey: ""},
		},
		Models: []ModelJSON{
			{
				Model:            "openai/gpt-5.6-terra",
				MaxTokens:        4096,
				Temperature:      0.2,
				MaxContextTokens: 0,
			},
		},
		Agent: AgentJSON{
			Model:                  "openai/gpt-5.6-terra",
			MaxTurns:               intPtr(AgentDefaultMaxTurns),
			LLMRetryMax:            intPtr(AgentDefaultLLMRetryMax),
			LLMRetryBaseMS:         AgentDefaultLLMRetryBaseMS,
			LLMFirstTokenTimeoutMS: intPtr(AgentDefaultLLMFirstTokenTimeoutMS),
			LLMStreamIdleTimeoutMS: intPtr(AgentDefaultLLMStreamIdleTimeoutMS),
			LoopGuard:              boolPtr(true),
			LoopToolRepeatLimit:    intPtr(AgentDefaultLoopToolRepeatLimit),
			LoopStreamRepeatCycles: intPtr(AgentDefaultLoopStreamRepeatCycles),
			LoopNudgeMax:           intPtr(AgentDefaultLoopNudgeMax),
			WaitForLimitResetMaxMS: intPtr(AgentDefaultWaitForLimitResetMaxMS),
		},
		Supervisor: Supervisor{
			StallSeconds:     intPtr(SupervisorDefaultStallSeconds),
			MaxNudges:        intPtr(SupervisorDefaultMaxNudges),
			MaxContinuations: intPtr(SupervisorDefaultMaxContinuations),
			LoopRepeat:       intPtr(SupervisorDefaultLoopRepeat),
			TokenBudget:      intPtr(0),
			Verify:           boolPtr(true),
			MaxChainSessions: intPtr(SupervisorDefaultMaxChainSessions),
		},
		Prompts: PromptsJSON{
			Dir:         "",
			AgentPrompt: "agent.md",
			PlanPrompt:  "plan.md",
			AskPrompt:   "ask.md",
		},
		// instructions.files only adds files after the AGENTS.md and
		// DESIGN.md documents, which are read without being listed.
		Instructions: InstructionsJSON{
			Files: DefaultInstructionFiles(),
		},
		// skills.dirs only adds directories to the default folders
		// (DefaultSkillDirs), which are read beside it and never written in.
		Skills: SkillsJSON{
			Dirs: []string{},
		},
		MCP: MCPJSON{ProjectTrust: ProjectTrustAsk, IdleTimeoutSeconds: intPtr(MCPDefaultIdleTimeoutSeconds)},
		Tools: ToolsJSON{
			Background: ToolBackgroundJSON{
				Enabled:               boolPtr(true),
				MaxConcurrent:         BackgroundDefaultMaxConcurrent,
				DefaultTimeoutSeconds: BackgroundDefaultTimeoutSeconds,
				MaxTimeoutSeconds:     BackgroundDefaultMaxTimeoutSeconds,
				OutputBufferBytes:     BackgroundDefaultOutputBufferBytes,
			},
			PreviewServer: ToolPreviewServerJSON{Enabled: boolPtr(true), Host: PreviewServerDefaultHost},
			PreviewPublish: ToolPreviewPublishJSON{
				Host:       PreviewPublishDefaultHost,
				Port:       PreviewPublishDefaultPort,
				TTLSeconds: PreviewPublishDefaultTTLSeconds,
				MaxBytes:   PreviewPublishDefaultMaxBytes,
			},
			Canvas: ToolCanvasJSON{Enabled: boolPtr(true), AllowCDN: boolPtr(true), ProjectTrust: ProjectTrustAsk},
			// ToolSettings also reads API keys from the process environment.
			WebSearch: ToolWebSearchJSON{
				Engines:              WebSearchDefaultEngines(),
				EngineTimeoutSeconds: WebSearchDefaultEngineTimeoutSeconds,
				TotalTimeoutSeconds:  WebSearchDefaultTotalTimeoutSeconds,
				MaxConcurrentEngines: WebSearchDefaultMaxConcurrent,
				SnippetChars:         WebSearchDefaultSnippetChars,
				CacheTTLSeconds:      WebSearchDefaultCacheTTLSeconds,
			},
			OutputLimits: ToolOutputLimitsJSON{
				Read:          intPtr(OutputLimitDefaultRead),
				Grep:          intPtr(OutputLimitDefaultGrep),
				Glob:          intPtr(OutputLimitDefaultGlob),
				PrintTree:     intPtr(OutputLimitDefaultPrintTree),
				RunCommand:    intPtr(OutputLimitDefaultRunCommand),
				SSHRunCommand: intPtr(OutputLimitDefaultSSHRunCommand),
				WebFetch:      intPtr(OutputLimitDefaultWebFetch),
				WebSearch:     intPtr(OutputLimitDefaultWebSearch),
				Default:       intPtr(OutputLimitDefaultDefault),
			},
		},
		Logger: LoggerJSON{
			Level:    LogLevelInfo,
			Outputs:  []string{LogOutputStderr},
			File:     "",
			Format:   "text",
			Rotation: LoggerRotationJSON{MaxSizeMB: 0, MaxFiles: 0},
		},
		Sessions: SessionsJSON{Dir: ""},
		Compaction: CompactionJSON{
			Enabled:          boolPtr(true),
			AutoEnabled:      boolPtr(true),
			ThresholdPercent: CompactionDefaultThresholdPercent,
			KeepRecentTurns:  intPtr(CompactionDefaultKeepRecentTurns),
			Model:            "",
			ResultEviction: ResultEvictionJSON{
				Enabled:        boolPtr(true),
				KeepRecent:     intPtr(ResultEvictionDefaultKeepRecent),
				MinResultBytes: intPtr(ResultEvictionDefaultMinResultBytes),
				StartPercent:   intPtr(ResultEvictionDefaultStartPercent),
			},
		},
		Memory: MemoryJSON{
			Enabled:          false,
			Model:            "",
			Dir:              "",
			RecallMaxTurns:   6,
			PersistMaxTurns:  12,
			CopilotMaxTokens: 4096,
			MaxSearchHits:    8,
			MaxNoteChars:     intPtr(MemoryDefaultMaxNoteChars),
		},
		Decisions: DecisionsJSON{
			Enabled:   false,
			Threshold: DecisionsDefaultThreshold,
		},
		Subagents: SubagentsJSON{
			Enabled:               boolPtr(true),
			Dirs:                  []string{}, // the default folders are read beside subagents.dirs
			ProjectTrust:          SubagentsProjectTrustAsk,
			MaxConcurrent:         SubagentsDefaultMaxConcurrent,
			MaxDepth:              intPtr(SubagentsDefaultMaxDepth),
			DefaultTimeoutSeconds: SubagentsDefaultTimeoutSeconds,
			MaxTurns:              0,
		},
		Hooks: HooksJSON{
			Enabled:               boolPtr(true),
			Files:                 DefaultHookFiles(),
			ProjectTrust:          ProjectTrustAsk,
			DefaultTimeoutSeconds: HooksDefaultTimeoutSeconds,
			StopLoopLimit:         HooksDefaultStopLoopLimit,
			MaxOutputChars:        HooksDefaultMaxOutputChars,
		},
		Scheduler: SchedulerJSON{
			Enabled:        false,
			MaxQueue:       10,
			Timeout:        "30m",
			RetainSessions: 5,
			ProjectTrust:   ProjectTrustAsk,
		},
		Gateways: GatewaysJSON{
			Telegram: TelegramGatewayJSON{ //nolint:gosec // G101: the default token is a reference to ${TELEGRAM_BOT_TOKEN}, not a token
				Enabled:          false,
				Token:            "${TELEGRAM_BOT_TOKEN}",
				RichMessages:     true,
				MiniApp:          TelegramMiniAppJSON{MenuButton: boolPtr(true)},
				DefaultAccess:    string(AccessAll),
				DefaultIsolation: string(IsolationIndividual),
			},
			Pachca: PachcaGatewayJSON{ //nolint:gosec // G101: the default token is a reference to ${PACHCA_BOT_TOKEN}, not a token
				Enabled:             false,
				Token:               "${PACHCA_BOT_TOKEN}",
				PollIntervalSeconds: PachcaPollIntervalDefault,
				DefaultAccess:       string(AccessAll),
				DefaultIsolation:    string(IsolationIndividual),
			},
		},
	}
}
