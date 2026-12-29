//go:build cli

package cli

import (
	"github.com/EvilFreelancer/coddy-agent/external/cli/tui"
	views "github.com/EvilFreelancer/coddy-agent/internal/extensionviews"
)

type panelHit struct {
	key               string
	revision          uint64
	x, y, w, h, index int
	draw              bool
	originX, originY  int
}

func panelClipHits(hits []panelHit, f views.Frame, lines []string, prefix, width, limit, focus int) []panelHit {
	// Preserve existing entries if the caller is collecting several frames.
	result := make([]panelHit, 0, len(hits)+1)
	if len(lines) > 0 && width > 0 && limit > 0 {
		result = append(result, panelHit{key: f.Key, revision: f.Revision, w: width, h: min(len(lines), limit), index: -1})
	}
	total := len(lines)
	for _, h := range hits {
		h.y += prefix
		h.originY += prefix
		originalY := h.y
		if total > limit {
			if focus >= limit-2 && focus < total-1 {
				start := min(focus-limit+3, total-limit+1)
				if h.y < start || h.y >= start+limit-1 {
					continue
				}
				h.y += 1 - start
				h.originY += 1 - start
			} else {
				if h.y >= limit-2 && h.y != total-1 {
					continue
				}
				if h.y == total-1 {
					h.originY += limit - 1 - h.y
					h.y = limit - 1
				}
			}
		}
		if h.y < 0 || h.y >= limit || originalY < 0 || originalY >= total {
			continue
		}
		maxX := width
		if tui.VisibleWidth(lines[originalY]) > width {
			maxX = max(0, width-1)
		}
		end := min(h.x+h.w, maxX)
		h.x = max(0, h.x)
		h.w = end - h.x
		if h.w <= 0 {
			continue
		}
		h.key = f.Key
		h.revision = f.Revision
		result = append(result, h)
	}
	return result
}
