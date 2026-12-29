package config

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// ComputerUseConfig controls model-driven desktop automation.
type ComputerUseConfig struct {
	Enable     bool                        `yaml:"enable,omitempty" json:"enable"`
	Backend    string                      `yaml:"backend" json:"backend"`
	Wayland    ComputerUseWaylandConfig    `yaml:"wayland" json:"wayland"`
	Screenshot ComputerUseScreenshotConfig `yaml:"screenshot" json:"screenshot"`
	Input      ComputerUseInputConfig      `yaml:"input" json:"input"`
	Safety     ComputerUseSafetyConfig     `yaml:"safety" json:"safety"`
	Scripts    ComputerUseScriptsConfig    `yaml:"scripts" json:"scripts"`
}

type ComputerUseWaylandConfig struct {
	IdleTimeoutSeconds int `yaml:"idle_timeout_seconds" json:"idle_timeout_seconds"`
}

// yaml.v3 silently truncates a fractional number when decoding into an int.
func (c *ComputerUseWaylandConfig) UnmarshalYAML(node *yaml.Node) error {
	var raw struct {
		IdleTimeoutSeconds any `yaml:"idle_timeout_seconds"`
	}
	raw.IdleTimeoutSeconds = c.IdleTimeoutSeconds
	if err := node.Decode(&raw); err != nil {
		return err
	}
	seconds, ok := raw.IdleTimeoutSeconds.(int)
	if !ok {
		return fmt.Errorf("computer_use.wayland.idle_timeout_seconds: expected an integer")
	}
	c.IdleTimeoutSeconds = seconds
	return nil
}

type ComputerUseScreenshotConfig struct {
	Resolution      string `yaml:"resolution" json:"resolution"`
	JPEGQuality     int    `yaml:"jpeg_quality" json:"jpeg_quality"`
	SettleTimeoutMS int    `yaml:"settle_timeout_ms" json:"settle_timeout_ms"`
}

type ComputerUseInputConfig struct {
	AllowMouse    bool `yaml:"allow_mouse" json:"allow_mouse"`
	AllowKeyboard bool `yaml:"allow_keyboard" json:"allow_keyboard"`
}

type ComputerUseSafetyConfig struct {
	ActionTimeoutSeconds int `yaml:"action_timeout_seconds" json:"action_timeout_seconds"`
}

type ComputerUseScriptsConfig struct {
	AllowScripts   bool `yaml:"allow_scripts" json:"allow_scripts"`
	MaxActions     int  `yaml:"max_actions" json:"max_actions"`
	DefaultActions int  `yaml:"default_actions" json:"default_actions"`
}

// DefaultComputerUseConfig returns the settings used when computer_use is omitted.
// Start here when constructing settings in Go; the zero value leaves the tool disabled
// but does not contain its operational defaults.
func DefaultComputerUseConfig() ComputerUseConfig {
	return ComputerUseConfig{
		Backend:    "auto",
		Wayland:    ComputerUseWaylandConfig{IdleTimeoutSeconds: 300},
		Screenshot: ComputerUseScreenshotConfig{Resolution: "source", JPEGQuality: 88, SettleTimeoutMS: 450},
		Input:      ComputerUseInputConfig{AllowMouse: true, AllowKeyboard: true},
		Safety:     ComputerUseSafetyConfig{ActionTimeoutSeconds: 60},
		Scripts:    ComputerUseScriptsConfig{AllowScripts: true, MaxActions: 10, DefaultActions: 1},
	}
}

const computerUseResolutionPattern = `^(source|[1-9][0-9]{2,3}x[1-9][0-9]{2,3})$`

var computerUseResolutionRE = regexp.MustCompile(computerUseResolutionPattern)

// ParseComputerUseResolution parses a custom WIDTHxHEIGHT or returns (0, 0, nil)
// for source, which means native dimensions. Custom dimensions must be
// 240-4096 and the area must not exceed 4096*2160 pixels.
func ParseComputerUseResolution(s string) (width, height int, err error) {
	if s == "source" {
		return 0, 0, nil
	}
	if !computerUseResolutionRE.MatchString(s) {
		return 0, 0, fmt.Errorf("expected source or WIDTHxHEIGHT in ASCII with no leading zeros, got %q", s)
	}
	w, h, _ := strings.Cut(s, "x")
	// The pattern has already verified that each dimension is a 3- or 4-digit integer.
	width, _ = strconv.Atoi(w)
	height, _ = strconv.Atoi(h)
	if width < 240 || width > 4096 || height < 240 || height > 4096 {
		return 0, 0, fmt.Errorf("width and height must each be 240 to 4096, got %s", s)
	}
	if width*height > 4096*2160 {
		return 0, 0, fmt.Errorf("area must not exceed %d pixels, got %s", 4096*2160, s)
	}
	return width, height, nil
}

func (c ComputerUseConfig) validate() error {
	switch c.Backend {
	case "auto", "xorg", "wayland", "native":
	default:
		return fmt.Errorf("computer_use.backend: expected auto, xorg, wayland or native, got %q", c.Backend)
	}
	if _, _, err := ParseComputerUseResolution(c.Screenshot.Resolution); err != nil {
		return fmt.Errorf("computer_use.screenshot.resolution: %w", err)
	}
	for _, field := range []struct {
		key                 string
		value, min, maximum int
	}{
		{"wayland.idle_timeout_seconds", c.Wayland.IdleTimeoutSeconds, 10, 3600},
		{"screenshot.jpeg_quality", c.Screenshot.JPEGQuality, 1, 100},
		{"screenshot.settle_timeout_ms", c.Screenshot.SettleTimeoutMS, 0, 5000},
		{"safety.action_timeout_seconds", c.Safety.ActionTimeoutSeconds, 1, 300},
		{"scripts.max_actions", c.Scripts.MaxActions, 1, 10},
		{"scripts.default_actions", c.Scripts.DefaultActions, 1, c.Scripts.MaxActions},
	} {
		if field.value < field.min || field.value > field.maximum {
			return fmt.Errorf("computer_use.%s: expected %d to %d, got %d", field.key, field.min, field.maximum, field.value)
		}
	}
	return nil
}
