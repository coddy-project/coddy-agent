package session

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

const (
	assetThumbnailMaxEdge   = 512
	assetThumbnailMaxPixels = 40_000_000
)

// SavePartsToAssets decodes every ImagePart DataURL and writes it to
// <sessionDir>/assets/<name> (read-only, 0o444).  Duplicate base names are
// disambiguated by inserting _1, _2, … before the extension.  The FilePath
// field of each part is populated in-place; parts without a DataURL are left
// unchanged.  When sessionDir is empty the function is a no-op.
func SavePartsToAssets(parts []llm.ImagePart, sessionDir string) error {
	if sessionDir == "" || len(parts) == 0 {
		return nil
	}
	assetsDir := AssetsPath(sessionDir)
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return fmt.Errorf("assets dir: %w", err)
	}
	seen := make(map[string]int, len(parts))
	for i := range parts {
		p := &parts[i]
		if p.DataURL == "" {
			continue
		}
		data, err := decodeDataURLBytes(p.DataURL)
		if err != nil {
			continue // best-effort; leave FilePath empty
		}
		name := uniqueAssetName(assetsDir, p.Name, seen)
		dest := filepath.Join(assetsDir, name)
		if err := writeReadOnly(dest, data); err != nil {
			return fmt.Errorf("write asset %s: %w", name, err)
		}
		p.FilePath = dest
		thumb, ok := makeImageThumbnail(data)
		if !ok {
			continue
		}
		if err := os.MkdirAll(AssetThumbnailsPath(sessionDir), 0o755); err != nil {
			return fmt.Errorf("thumbnail dir: %w", err)
		}
		thumbPath := AssetThumbnailPath(sessionDir, name)
		if err := writeReadOnly(thumbPath, thumb); err != nil {
			return fmt.Errorf("write thumbnail %s: %w", name, err)
		}
		p.ThumbnailPath = thumbPath
	}
	return nil
}

// makeImageThumbnail returns a PNG bounded to assetThumbnailMaxEdge while
// preserving aspect ratio. Unsupported or unreasonably large images keep their
// original asset but do not get a transcript preview.
func makeImageThumbnail(data []byte) ([]byte, bool) {
	return makeImageThumbnailWithin(data, assetThumbnailMaxPixels)
}

// makeImageThumbnailWithin is makeImageThumbnail for pictures of at most
// maxPixels: the whole picture is decoded to make the preview.
func makeImageThumbnailWithin(data []byte, maxPixels int64) ([]byte, bool) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, false
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if pixels <= 0 || pixels > maxPixels {
		return nil, false
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	srcBounds := src.Bounds()
	srcW, srcH := srcBounds.Dx(), srcBounds.Dy()
	dstW, dstH := srcW, srcH
	if srcW > assetThumbnailMaxEdge || srcH > assetThumbnailMaxEdge {
		if srcW >= srcH {
			dstW = assetThumbnailMaxEdge
			dstH = max(1, int(int64(srcH)*assetThumbnailMaxEdge/int64(srcW)))
		} else {
			dstH = assetThumbnailMaxEdge
			dstW = max(1, int(int64(srcW)*assetThumbnailMaxEdge/int64(srcH)))
		}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if dstW == srcW && dstH == srcH {
		draw.Draw(dst, dst.Bounds(), src, srcBounds.Min, draw.Src)
	} else {
		downsampleThumbnail(dst, src)
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, dst); err != nil {
		return nil, false
	}
	return encoded.Bytes(), true
}

// downsampleThumbnail averages source-pixel overlap without a source-sized
// intermediate buffer. RGBA returns premultiplied components.
func downsampleThumbnail(dst *image.NRGBA, src image.Image) {
	bounds := src.Bounds()
	sw, sh := int64(bounds.Dx()), int64(bounds.Dy())
	dw, dh := int64(dst.Bounds().Dx()), int64(dst.Bounds().Dy())
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	for y := int64(0); y < dh; y++ {
		y0, y1 := y*sh, (y+1)*sh
		for x := int64(0); x < dw; x++ {
			x0, x1 := x*sw, (x+1)*sw
			var r, g, b, a uint64
			for sy := y0 / dh; sy < (y1+dh-1)/dh; sy++ {
				wy := min(y1, (sy+1)*dh) - max(y0, sy*dh)
				for sx := x0 / dw; sx < (x1+dw-1)/dw; sx++ {
					wx := min(x1, (sx+1)*dw) - max(x0, sx*dw)
					if wx <= 0 || wy <= 0 {
						continue
					}
					weight := uint64(wx) * uint64(wy)
					pr, pg, pb, pa := src.At(bounds.Min.X+int(sx), bounds.Min.Y+int(sy)).RGBA()
					r += uint64(pr) * weight
					g += uint64(pg) * weight
					b += uint64(pb) * weight
					a += uint64(pa) * weight
				}
			}
			// Each cell has weight sw*sh, at most 40 million under the decode cap.
			n := uint64(sw) * uint64(sh)
			dst.Set(int(x), int(y), color.RGBA64{R: thumbnailChannel(r / n), G: thumbnailChannel(g / n), B: thumbnailChannel(b / n), A: thumbnailChannel(a / n)})
		}
	}
}

func thumbnailChannel(value uint64) uint16 {
	if value > 65535 {
		return 65535
	}
	return uint16(value)
}

// decodeDataURLBytes decodes the payload of a data URI.
// Supports base64-encoded and plain (URL-encoded) data URIs.
func decodeDataURLBytes(dataURL string) ([]byte, error) {
	comma := strings.IndexByte(dataURL, ',')
	if comma < 0 {
		return []byte(dataURL), nil
	}
	header := dataURL[:comma]
	payload := dataURL[comma+1:]
	if strings.Contains(header, ";base64") {
		return base64.StdEncoding.DecodeString(payload)
	}
	return []byte(payload), nil
}

// uniqueAssetName returns a base name that does not collide with an existing
// file in assetsDir.  seen tracks how many times each base name was requested.
func uniqueAssetName(assetsDir, name string, seen map[string]int) string {
	if name == "" {
		name = "file"
	}
	// Sanitise: strip path separators so the name stays under assetsDir.
	name = filepath.Base(filepath.Clean(name))
	if name == "." || name == "/" {
		name = "file"
	}

	base := name
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)

	seen[base]++
	if seen[base] == 1 {
		if _, err := os.Stat(filepath.Join(assetsDir, name)); err == nil {
			// File already present from a previous request — use counter.
			seen[base]++
		} else {
			return name
		}
	}
	for n := seen[base] - 1; ; n++ {
		candidate := fmt.Sprintf("%s_%d%s", stem, n, ext)
		if _, err := os.Stat(filepath.Join(assetsDir, candidate)); os.IsNotExist(err) {
			seen[base] = n + 1
			return candidate
		}
	}
}

// writeReadOnly writes data to path atomically and sets permissions to 0o444.
func writeReadOnly(path string, data []byte) error {
	// Write via a temp file in the same directory for atomicity.
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".asset.tmp.")
	if err != nil {
		return err
	}
	tmp := f.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Chmod(tmp, 0o600)
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o444); err != nil {
		return err
	}
	// Unlike POSIX rename, Windows refuses to replace a read-only destination.
	// Only regular assets are made writable, never a link planted at the path.
	if runtime.GOOS == "windows" {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			if err := os.Chmod(path, 0o600); err != nil {
				return err
			}
			defer func() {
				if !committed {
					_ = os.Chmod(path, info.Mode().Perm())
				}
			}()
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	committed = true
	return nil
}
