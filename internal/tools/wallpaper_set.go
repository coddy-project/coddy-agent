package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tooling"
)

const WallpaperSetToolName = "wallpaper_set"

type WallpaperProposal = tooling.WallpaperProposal

func WallpaperSetTool() *tooling.Tool {
	return &tooling.Tool{
		Definition: llm.ToolDefinition{
			Name:        WallpaperSetToolName,
			Description: "Propose a workspace raster or a generated image from this session as wallpaper. Only the live web UI can show the proposal; the user must confirm it before anything changes. Supply exactly one of path or name.",
			InputSchema: map[string]interface{}{"type": "object", "additionalProperties": false, "properties": map[string]interface{}{
				"path": map[string]interface{}{"type": "string", "description": "Workspace-relative image path."},
				"name": map[string]interface{}{"type": "string", "description": "Name of a generated image in this session."},
			},
			},
		},
		RequiresPermission: true,
		Execute:            executeWallpaperSet,
	}
}

func wallpaperRaster(data []byte) bool {
	switch http.DetectContentType(data) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	default:
		return false
	}
}

func executeWallpaperSet(_ context.Context, raw string, env *tooling.Env) (string, error) {
	if env == nil || env.SubagentDepth > 0 || env.EvalScript {
		return "", fmt.Errorf("wallpaper_set is unavailable in child sessions and scripts")
	}
	// Read exactly one property, including in the presence of duplicate keys.
	d := json.NewDecoder(strings.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') || !d.More() {
		return "", fmt.Errorf("expected one path or generated image name")
	}
	key, err := d.Token()
	if err != nil {
		return "", err
	}
	var value string
	if err := d.Decode(&value); err != nil {
		return "", err
	}
	if d.More() || value == "" || !json.Valid([]byte(raw)) || env.SessionID == "" {
		return "", fmt.Errorf("supply exactly one path or generated image name in a persisted session")
	}
	var p WallpaperProposal
	switch key {
	case "path":
		if !filepath.IsLocal(value) {
			return "", fmt.Errorf("expected workspace-relative path")
		}
		a, err := session.CaptureCheckedArtifact(env.SessionDir, env.CWD, value, wallpaperRaster)
		if err != nil {
			return "", err
		}
		p = WallpaperProposal{Kind: "artifact", Name: a.Name, ID: a.ID, URL: session.ArtifactRoute(env.SessionID, a.ID) + "/preview"}
	case "name":
		if env.GeneratedWallpaper == nil {
			return "", fmt.Errorf("generated images are unavailable")
		}
		name, data, err := env.GeneratedWallpaper(value)
		if err != nil {
			return "", err
		}
		if !wallpaperRaster(data) {
			return "", fmt.Errorf("generated image is not a supported raster")
		}
		p = WallpaperProposal{Kind: "generated", Name: name, URL: session.AssetRoute(env.SessionID, name)}
	default:
		return "", fmt.Errorf("expected path or name")
	}
	result := struct {
		Wallpaper WallpaperProposal `json:"wallpaper"`

		Message string `json:"message"`
	}{Wallpaper: p, Message: "Wallpaper proposed. The user must confirm in the live web UI before it changes."}

	b, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	if env.ProposeWallpaper != nil {
		env.ProposeWallpaper(p)
	}
	return string(b), nil
}
