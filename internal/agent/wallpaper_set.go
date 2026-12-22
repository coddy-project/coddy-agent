package agent

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/tools"
)

func (a *Agent) generatedWallpaper(name string) (string, []byte, error) {
	if name == "" || strings.ContainsAny(name, `/\`) {
		return "", nil, fmt.Errorf("invalid generated image name")
	}
	var asset string
	for _, msg := range a.state.GetMessages() {
		if msg.Role != llm.RoleAssistant {
			continue
		}
		for _, img := range msg.ImageParts {
			if (img.Name == name || filepath.Base(img.FilePath) == name) && strings.HasPrefix(img.Name, "generated-") && img.FilePath != "" {
				candidate := filepath.Base(img.FilePath)
				if asset != "" && asset != candidate {
					return "", nil, fmt.Errorf("generated image name is ambiguous; use its asset name")
				}
				asset = candidate
			}
		}
	}
	if asset == "" {
		return "", nil, fmt.Errorf("generated image not found in this session")
	}
	data, err := session.ReadToolImageAsset(a.state.GetPersistedSessionDir(), asset, session.ArtifactMaxBytes)
	if err != nil {
		return "", nil, err
	}
	return asset, data, nil
}

func wallpaperProposalMeta(meta map[string]interface{}, p tools.WallpaperProposal) map[string]interface{} {
	if meta == nil {
		meta = map[string]interface{}{}
	}
	coddy, _ := meta["coddy"].(map[string]interface{})
	if coddy == nil {
		coddy = map[string]interface{}{}
		meta["coddy"] = coddy
	}
	coddy["wallpaper"] = p
	return meta
}
