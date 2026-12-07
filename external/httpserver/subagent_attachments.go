//go:build http

package httpserver

import (
	"encoding/base64"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"unicode"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
	"github.com/EvilFreelancer/coddy-agent/internal/subagents"
)

const (
	maxChildAttachments     = 4
	maxChildAttachmentBytes = 4 << 20
	maxChildAttachmentTotal = 8 << 20
	// Include JSON fields and the worst-case escaping of the prompt text.
	maxChildMessageBody = (maxChildAttachmentTotal+2)/3*4 + 8*subagents.MaxPromptBytes
)

type childAttachment struct {
	Name     string `json:"name"`
	MIMEType string `json:"mimeType"`
	Data     string `json:"data"`
}

func decodeChildAttachments(in []childAttachment) ([]acp.ImagePartRef, error) {
	if len(in) > maxChildAttachments {
		return nil, fmt.Errorf("at most %d attachments are allowed", maxChildAttachments)
	}
	var out []acp.ImagePartRef
	total := 0
	for i, a := range in {
		typ, params, err := mime.ParseMediaType(a.MIMEType)
		if !safeChildAttachmentName(a.Name) || err != nil || len(params) != 0 || !strings.Contains(typ, "/") || len(typ) > 127 || strings.ContainsAny(typ, "*%#&") {
			return nil, fmt.Errorf("attachment %d requires a safe filename and a media type without parameters", i+1)
		}
		if len(a.Data) == 0 || len(a.Data) > base64.StdEncoding.EncodedLen(maxChildAttachmentBytes) || strings.ContainsAny(a.Data, "\r\n") {
			return nil, fmt.Errorf("attachment %d requires nonempty base64 data (at most 4 MiB decoded)", i+1)
		}
		raw, err := base64.StdEncoding.Strict().DecodeString(a.Data)
		if err != nil || len(raw) > maxChildAttachmentBytes {
			return nil, fmt.Errorf("invalid base64 data or size for attachment %d", i+1)
		}
		total += len(raw)
		if total > maxChildAttachmentTotal {
			return nil, fmt.Errorf("attachments exceed 8 MiB total")
		}
		detected := http.DetectContentType(raw)
		if strings.HasPrefix(detected, "image/") || (strings.HasPrefix(typ, "image/") && typ != "image/svg+xml") {
			switch typ {
			case "image/png", "image/jpeg", "image/gif", "image/webp":
				if typ != detected {
					return nil, fmt.Errorf("attachment %d does not match its image media type", i+1)
				}
			default:
				return nil, fmt.Errorf("attachment %d requires a matching PNG, JPEG, GIF, or WebP media type", i+1)
			}
		}
		out = append(out, acp.ImagePartRef{Name: a.Name, DataURL: "data:" + typ + ";base64," + a.Data})
	}
	return out, nil
}

func safeChildAttachmentName(name string) bool {
	if len(name) == 0 || len(name) > 128 || strings.TrimSpace(name) != name || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") {
		return false
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsNumber(r) && !strings.ContainsRune("._- ()", r) {
			return false
		}
	}
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch strings.TrimSpace(stem) {
	case "CON", "PRN", "AUX", "NUL":
		return false
	}
	stem = strings.TrimSpace(stem)
	if strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT") {
		switch stem[3:] {
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return false
		}
	}
	return true
}
