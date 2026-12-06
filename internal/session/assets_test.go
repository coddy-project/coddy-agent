package session

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/llm"
)

func makeDataURL(mime, content string) string {
	enc := base64.StdEncoding.EncodeToString([]byte(content))
	return "data:" + mime + ";base64," + enc
}

func TestSavePartsToAssets_NoOp(t *testing.T) {
	// No sessionDir — nothing written, no error.
	parts := []llm.ImagePart{{DataURL: makeDataURL("text/plain", "hello"), Name: "a.txt"}}
	if err := SavePartsToAssets(parts, ""); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if parts[0].FilePath != "" {
		t.Fatalf("expected empty FilePath, got %q", parts[0].FilePath)
	}
}

func TestSavePartsToAssets_SingleFile(t *testing.T) {
	dir := t.TempDir()
	content := "The secret number is 42."
	parts := []llm.ImagePart{
		{DataURL: makeDataURL("text/plain", content), Name: "note.txt"},
	}
	if err := SavePartsToAssets(parts, dir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := filepath.Join(AssetsPath(dir), "note.txt")
	if parts[0].FilePath != want {
		t.Fatalf("FilePath = %q, want %q", parts[0].FilePath, want)
	}
	got, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if string(got) != content {
		t.Fatalf("content = %q, want %q", string(got), content)
	}
	// Verify read-only permissions.
	fi, _ := os.Stat(want)
	if fi.Mode().Perm() != 0o444 {
		t.Fatalf("perm = %o, want 0444", fi.Mode().Perm())
	}
}

func TestSavePartsToAssets_MultipleFiles(t *testing.T) {
	dir := t.TempDir()
	parts := []llm.ImagePart{
		{DataURL: makeDataURL("text/plain", "file1"), Name: "doc.txt"},
		{DataURL: makeDataURL("text/plain", "file2"), Name: "doc.txt"}, // duplicate name
		{DataURL: makeDataURL("text/plain", "file3"), Name: "img.png"},
	}
	if err := SavePartsToAssets(parts, dir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assetsDir := AssetsPath(dir)

	// First file should keep its name.
	if parts[0].FilePath != filepath.Join(assetsDir, "doc.txt") {
		t.Errorf("parts[0].FilePath = %q, want doc.txt", parts[0].FilePath)
	}
	// Duplicate should get a disambiguated name.
	if parts[1].FilePath == parts[0].FilePath {
		t.Errorf("duplicate file should have different path")
	}
	if parts[1].FilePath == "" {
		t.Errorf("duplicate file path should not be empty")
	}
	// Third file: different name, no collision.
	if parts[2].FilePath != filepath.Join(assetsDir, "img.png") {
		t.Errorf("parts[2].FilePath = %q, want img.png", parts[2].FilePath)
	}

	// All three files must have distinct paths and readable content.
	paths := map[string]bool{}
	for i, p := range parts {
		if paths[p.FilePath] {
			t.Errorf("parts[%d]: duplicate FilePath %q", i, p.FilePath)
		}
		paths[p.FilePath] = true
		if _, err := os.ReadFile(p.FilePath); err != nil {
			t.Errorf("parts[%d]: read %q: %v", i, p.FilePath, err)
		}
	}
}

func TestSavePartsToAssets_EmptyDataURL(t *testing.T) {
	dir := t.TempDir()
	parts := []llm.ImagePart{
		{DataURL: "", Name: "empty.txt"},
	}
	if err := SavePartsToAssets(parts, dir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if parts[0].FilePath != "" {
		t.Fatalf("empty DataURL should leave FilePath empty")
	}
}

func TestSavePartsToAssets_CreatesPersistedImageThumbnail(t *testing.T) {
	dir := t.TempDir()
	src := image.NewRGBA(image.Rect(0, 0, 320, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 320; x++ {
			src.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y), B: 120, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, src); err != nil {
		t.Fatal(err)
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
	parts := []llm.ImagePart{{DataURL: dataURL, Name: "wide.png"}}

	if err := SavePartsToAssets(parts, dir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if parts[0].ThumbnailPath == "" {
		t.Fatal("expected ThumbnailPath to be populated")
	}
	if filepath.Dir(parts[0].ThumbnailPath) != AssetThumbnailsPath(dir) {
		t.Fatalf("thumbnail path %q is outside thumbnail directory", parts[0].ThumbnailPath)
	}
	f, err := os.Open(parts[0].ThumbnailPath)
	if err != nil {
		t.Fatalf("open thumbnail: %v", err)
	}
	defer func() { _ = f.Close() }()
	thumb, err := png.Decode(f)
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	if got := thumb.Bounds().Dx(); got != 320 {
		t.Fatalf("thumbnail width = %d, want 320", got)
	}
	if got := thumb.Bounds().Dy(); got != 80 {
		t.Fatalf("thumbnail height = %d, want 80", got)
	}
}

// A name a client chose - a messenger's document name, a browser's file
// name - never lands outside the assets folder: "..", "." and a path are
// reduced to a plain name inside it.
func TestSavePartsToAssets_NamesStayInsideTheFolder(t *testing.T) {
	dir := t.TempDir()
	parts := []llm.ImagePart{
		{DataURL: makeDataURL("text/plain", "one"), Name: ".."},
		{DataURL: makeDataURL("text/plain", "two"), Name: "."},
		{DataURL: makeDataURL("text/plain", "three"), Name: "../../escape.txt"},
	}
	if err := SavePartsToAssets(parts, dir); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for i, p := range parts {
		if filepath.Dir(p.FilePath) != AssetsPath(dir) {
			t.Fatalf("part %d (%q) saved at %q, outside %q", i, p.Name, p.FilePath, AssetsPath(dir))
		}
	}
	if filepath.Base(parts[2].FilePath) != "escape.txt" {
		t.Fatalf("a path kept more than its last element: %q", parts[2].FilePath)
	}
}

func TestImageThumbnailBoundsAndFiltering(t *testing.T) {
	for _, tc := range []struct {
		name               string
		w, h, wantW, wantH int
	}{
		{"wide", 2048, 512, 512, 128}, {"portrait", 300, 1200, 128, 512},
		{"small", 320, 80, 320, 80}, {"thin", 2048, 1, 512, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := image.NewNRGBA(image.Rect(0, 0, tc.w, tc.h))
			for y := 0; y < tc.h; y++ {
				for x := 0; x < tc.w; x++ {
					v := uint8(0)
					if x%2 == 0 {
						v = 255
					}
					src.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
				}
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, src); err != nil {
				t.Fatal(err)
			}
			data, ok := makeImageThumbnail(buf.Bytes())
			if !ok {
				t.Fatal("thumbnail rejected")
			}
			thumb, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if got := thumb.Bounds().Size(); got.X != tc.wantW || got.Y != tc.wantH {
				t.Fatalf("size = %v, want %dx%d", got, tc.wantW, tc.wantH)
			}
			if tc.name == "wide" {
				r, _, _, _ := thumb.At(100, 50).RGBA()
				if r < 100*257 || r > 155*257 {
					t.Fatalf("striped image was not filtered: red=%d", r/257)
				}
			}
		})
	}
}

func TestImageThumbnailTransparencyAndNarrowImages(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
	}{
		{"horizontal", 1024, 1},
		{"vertical", 1, 1024},
		{"unchanged", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := image.NewNRGBA(image.Rect(0, 0, tc.w, tc.h))
			for y := 0; y < tc.h; y++ {
				for x := 0; x < tc.w; x++ {
					c := color.NRGBA{R: 255, A: 255}
					if (x+y)%2 != 0 {
						c = color.NRGBA{B: 255, A: 0}
					}
					src.SetNRGBA(x, y, c)
				}
			}
			var input bytes.Buffer
			if err := png.Encode(&input, src); err != nil {
				t.Fatal(err)
			}
			data, ok := makeImageThumbnail(input.Bytes())
			if !ok {
				t.Fatal("thumbnail rejected")
			}
			thumb, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			wantW, wantH, wantAlpha := min(tc.w, 512), min(tc.h, 512), uint8(127)
			if tc.name == "unchanged" {
				wantAlpha = 255
			}
			if got := thumb.Bounds().Size(); got.X != wantW || got.Y != wantH {
				t.Fatalf("size = %v, want %dx%d", got, wantW, wantH)
			}
			got := color.NRGBAModel.Convert(thumb.At(0, 0)).(color.NRGBA)
			if got.R < 254 || got.G != 0 || got.B != 0 || got.A != wantAlpha {
				t.Fatalf("pixel = %#v, want red with alpha %d", got, wantAlpha)
			}
		})
	}
}

func TestImageThumbnailFractionalBoxWeights(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 768, 1))
	for x := 0; x < 768; x++ {
		v := uint8(0)
		if x%2 == 0 {
			v = 255
		}
		src.SetNRGBA(x, 0, color.NRGBA{R: v, G: v, B: v, A: 255})
	}
	var input bytes.Buffer
	if err := png.Encode(&input, src); err != nil {
		t.Fatal(err)
	}
	data, ok := makeImageThumbnail(input.Bytes())
	if !ok {
		t.Fatal("thumbnail rejected")
	}
	thumb, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := thumb.Bounds().Size(); got != image.Pt(512, 1) {
		t.Fatalf("size = %v, want 512x1", got)
	}
	for x := 0; x < 512; x++ {
		want := uint8(170)
		if x%4 >= 2 {
			want = 85
		}
		got := color.NRGBAModel.Convert(thumb.At(x, 0)).(color.NRGBA)
		if got != (color.NRGBA{R: want, G: want, B: want, A: 255}) {
			t.Fatalf("pixel %d = %#v, want gray %d", x, got, want)
		}
	}
}

func BenchmarkDownsampleThumbnail4K(b *testing.B) {
	src := image.NewNRGBA(image.Rect(0, 0, 3840, 2160))
	dst := image.NewNRGBA(image.Rect(0, 0, 512, 288))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		downsampleThumbnail(dst, src)
	}
}
