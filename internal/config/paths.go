package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/credentials"
)

// Environment variable names for path resolution.
const (
	EnvCODDYHome   = "CODDY_HOME"
	EnvCODDYCWD    = "CODDY_CWD"
	EnvCODDYConfig = "CODDY_CONFIG"
)

const (
	defaultHomeDirName = ".coddy"
	defaultConfigName  = "config.yaml"
)

// CodexAuthPath returns the Coddy-managed OAuth credential path for one Codex
// provider. Provider names are validated before this path is used by HTTP
// handlers or loaded configuration.
func CodexAuthPath(home, providerName string) string {
	return providerAuthFile(home, providerName, "codex-auth.json")
}

// NeuralDeepAuthPath returns the Coddy-managed hub credential path for one
// neuraldeep provider (the key obtained via `coddy providers login`).
func NeuralDeepAuthPath(home, providerName string) string {
	return providerAuthFile(home, providerName, "neuraldeep-auth.json")
}

// OpenCodeAuthPath returns the Coddy-managed credential path for one opencode
// provider (the API key stored by `coddy providers login opencode`).
func OpenCodeAuthPath(home, providerName string) string {
	return providerAuthFile(home, providerName, "opencode-auth.json")
}

// DevinAuthPath returns the Coddy-managed session-token path for one devin
// provider (the credential obtained via `coddy providers login`).
func DevinAuthPath(home, providerName string) string {
	return providerAuthFile(home, providerName, "devin-auth.json")
}

// ProviderAuthPath resolves the managed credential path for a provider by its
// type. For Kimi it is a directory containing region-specific credentials.
// Providers that authenticate with a plain api_key have no managed
// credential and get "". Every ProviderInput construction site must use this
// helper so all surfaces agree on where a login is stored.
func ProviderAuthPath(home, providerName, providerType string) string {
	switch strings.TrimSpace(providerType) {
	case "codex":
		return CodexAuthPath(home, providerName)
	case "neuraldeep":
		return NeuralDeepAuthPath(home, providerName)
	case "opencode":
		return OpenCodeAuthPath(home, providerName)
	case "devin":
		return DevinAuthPath(home, providerName)
	case "kimi":
		return ""
	default:
		return ""
	}
}

func providerAuthFile(home, providerName, leaf string) string {
	home = strings.TrimSpace(home)
	providerName = strings.TrimSpace(providerName)
	if home == "" || !validProviderName.MatchString(providerName) {
		return ""
	}
	return filepath.Join(home, "providers", providerName, leaf)
}

// Paths holds resolved CODDY_HOME, process working directory (CODDY_CWD), and config file path.
type Paths struct {
	// Home is the agent state directory (default ~/.coddy). Holds config.yaml, sessions, skills, logs.
	Home string
	// CWD is the default agent working directory when the client omits cwd (default: process cwd at resolve time).
	CWD string
	// ConfigPath is the YAML file to load (default: <Home>/config.yaml).
	ConfigPath string
	// Credentials is supplied only by the embedding host, never by YAML.
	Credentials *credentials.Host `json:"-" yaml:"-"`
}

// CLIPaths captures CLI flag overrides. Empty fields fall back to env then built-in defaults.
type CLIPaths struct {
	Home        string
	CWD         string
	Config      string
	Credentials *credentials.Host
}

// Resolve computes Home, CWD, and ConfigPath. Order: CLI flag, env, default.
func Resolve(cli CLIPaths) (Paths, error) {
	p := Paths{Credentials: cli.Credentials}

	switch strings.TrimSpace(cli.Home) {
	case "":
		if v := strings.TrimSpace(os.Getenv(EnvCODDYHome)); v != "" {
			p.Home = v
		} else {
			home, err := os.UserHomeDir()
			if err != nil {
				return Paths{}, fmt.Errorf("resolve %s: %w", EnvCODDYHome, err)
			}
			p.Home = filepath.Join(home, defaultHomeDirName)
		}
	default:
		p.Home = cli.Home
	}

	switch strings.TrimSpace(cli.CWD) {
	case "":
		if v := strings.TrimSpace(os.Getenv(EnvCODDYCWD)); v != "" {
			abs, err := filepath.Abs(v)
			if err != nil {
				return Paths{}, fmt.Errorf("resolve %s: %w", EnvCODDYCWD, err)
			}
			p.CWD = abs
		} else {
			cwd, err := os.Getwd()
			if err != nil {
				return Paths{}, fmt.Errorf("resolve cwd: %w", err)
			}
			p.CWD = cwd
		}
	default:
		abs, err := filepath.Abs(cli.CWD)
		if err != nil {
			return Paths{}, fmt.Errorf("resolve cwd flag: %w", err)
		}
		p.CWD = abs
	}

	switch strings.TrimSpace(cli.Config) {
	case "":
		if v := strings.TrimSpace(os.Getenv(EnvCODDYConfig)); v != "" {
			p.ConfigPath = v
		} else {
			p.ConfigPath = filepath.Join(p.Home, defaultConfigName)
		}
	default:
		p.ConfigPath = cli.Config
	}

	var err error
	p.Home, err = absoluteIfPossible(p.Home)
	if err != nil {
		return Paths{}, err
	}
	p.CWD, err = absoluteIfPossible(p.CWD)
	if err != nil {
		return Paths{}, err
	}
	p.ConfigPath, err = absoluteIfPossible(p.ConfigPath)
	if err != nil {
		return Paths{}, err
	}

	return p, nil
}

// ExpandPathVars substitutes ${CODDY_HOME} and ${CWD}, then expands ~.
// Use for process-scoped path fields (sessions.dir, memory.dir,
// logger.file) whose ${CWD} means the default working directory. The raw config
// body goes through expandConfigBody instead, which keeps ${CWD} in place for
// the per-session consumers (skills, subagents, hooks, prompts, MCP servers).
// Substituted paths use forward slashes so the result can also be spliced into
// raw YAML, where backslashes inside double-quoted scalars (Windows paths like
// C:\Users\...) would be parsed as escape sequences and break the document.
// Forward-slash paths remain valid for os and filepath functions on Windows.
func ExpandPathVars(s string, p Paths) string {
	s = strings.ReplaceAll(s, "${CODDY_HOME}", yamlSafePath(p.Home))
	s = strings.ReplaceAll(s, "${CWD}", yamlSafePath(p.CWD))
	return expandHome(s)
}

// yamlSafePath converts backslashes to forward slashes so a path can be substituted
// into YAML text without introducing escape sequences.
func yamlSafePath(path string) string {
	return strings.ReplaceAll(path, `\`, "/")
}

// ExpandCODDYHomeOnly substitutes ${CODDY_HOME} and expands ~. Leaves ${CWD} for per-session expansion.
func ExpandCODDYHomeOnly(s string, p Paths) string {
	s = strings.ReplaceAll(s, "${CODDY_HOME}", p.Home)
	return expandHome(s)
}

func absoluteIfPossible(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", nil
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	return filepath.Abs(path)
}

// ProviderConfigAuthPath selects a managed credential without relying on a Kimi row name.
func ProviderConfigAuthPath(home string, p ProviderConfig) string {
	if p.Type == "kimi" {
		return KimiIdentityDir(home, p.KimiIdentity)
	}
	return ProviderAuthPath(home, p.Name, p.Type)
}
