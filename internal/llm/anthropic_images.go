package llm

import (
	"encoding/base64"
	"fmt"
	"image"
	_ "image/gif"  // register metadata decoder
	_ "image/jpeg" // register metadata decoder
	_ "image/png"  // register metadata decoder
	"strings"

	_ "golang.org/x/image/webp" // register metadata decoder
)

const (
	anthropicMaxImageBytes = 15 * (1 << 18) // 3.75 MiB before base64, 5 MiB after
	anthropicMaxImageSide  = 8000
)

// anthropicImageOmission reports only provider size limits. Use the encoded
// length for the byte limit, and read image metadata without expanding the
// full base64 payload or decoding pixels on each replay.
func anthropicImageOmission(name, payload string) string {
	var reason string
	if len(payload) > base64.StdEncoding.EncodedLen(anthropicMaxImageBytes) &&
		len(payload)-strings.Count(payload, "\n")-strings.Count(payload, "\r") > base64.StdEncoding.EncodedLen(anthropicMaxImageBytes) {
		// The limit is a multiple of three bytes, so even a quartet with two
		// padding characters beyond the limit represents at least one byte.
		reason = "it exceeds 3.75 MiB before base64 encoding"
	} else if cfg, _, err := image.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(payload))); err == nil &&
		(cfg.Width > anthropicMaxImageSide || cfg.Height > anthropicMaxImageSide) {
		reason = fmt.Sprintf("it is %dx%d pixels; the limit is %d pixels per side", cfg.Width, cfg.Height, anthropicMaxImageSide)
	}
	if reason == "" {
		return ""
	}
	if name == "" {
		name = "unnamed image"
	}
	return fmt.Sprintf("[Image %q not sent to Anthropic: %s. Resize or compress the image and attach it again.]", name, reason)
}
