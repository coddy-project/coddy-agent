package product

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/extensions"
)

func put(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}
func pack(t *testing.T, dir, id, v string) {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range map[string]string{
		"manifest.json": fmt.Sprintf(`{"api":4,"id":%q,"version":%q,"name":"Test","ui":{"entry":"main.js"}}`, id, v),
		"main.js":       "export function activate(){}",
	} {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "extensions", id+".zip"), b.Bytes())
}

func TestProductUpdate(t *testing.T) {
	base, source := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(source, "extensions"), 0700); err != nil {
		t.Fatal(err)
	}
	pack(t, source, "app", "1.0.0")
	pack(t, source, "lib", "1.2.0")
	path := filepath.Join(source, "product.json")
	profile := `{"id":"studio","name":"Studio","extensions":["app","lib"],"dependencies":{"app":{"lib":">=1.0.0 <2.0.0"}},"portable":{"app":{"visible":[],"color":["red","blue"]}},"migrations":[{"extension":"app","from":"<2.0.0","rename":{"show":"visible"}}]}`
	put(t, path, []byte(profile))
	if _, err := Install(base, path); err != nil {
		t.Fatal(err)
	}
	current := func(fn func(Release)) {
		t.Helper()
		if err := WithActive(base, "studio", func(r Release) error { fn(r); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	var first, home string
	current(func(r Release) {
		first, home = r.Dir, r.Home
		root, _, err := readValues(r.ConfigPath())
		if err != nil || root == nil || len(root.Content[0].Content) == 0 {
			t.Fatalf("initial configuration must be a non-empty mapping for hot reload: %v", err)
		}
		stop := r.Bind()
		defer stop()
		list, err := extensions.NewStore(home).List()
		if err != nil || len(list) != 2 || list[0].ID != "lib" || !list[1].Enabled {
			t.Fatal(list, err)
		}
		store := extensions.NewStore(home)
		if _, err := store.SetEnabled("lib", list[0].SHA256, false); err == nil {
			t.Fatal("disabled live dependency")
		}
		if _, err := store.SetEnabled("app", list[1].SHA256, false); err != nil {
			t.Fatal(err)
		}
		if _, err := store.SetEnabled("lib", list[0].SHA256, false); err != nil {
			t.Fatal(err)
		}
		if _, err := store.SetEnabled("app", list[1].SHA256, true); err == nil {
			t.Fatal("enabled without lib")
		}
		if p, ok := ForHome(home); !ok || p.Name != "Studio" {
			t.Fatal(p)
		}
		put(t, r.ConfigPath(), []byte("providers: [{name: demo, api_key: PRIVATE}]\nextension_values:\n  app: {show: true, color: red, token: SECRET}\n"))
	})
	for _, bad := range []string{
		strings.Replace(profile, "\"lib\":\">=", "\"absent\":\">=", 1),
		strings.Replace(profile, "<2.0.0", "<1.0.0", 1),
		strings.Replace(profile, "\"dependencies\":{", `"dependencies":{"lib":{"app":">=1.0.0"},`, 1),
		strings.Replace(profile, `"id":`, `"sha256":{"app":"wrong"},"id":`, 1),
	} {
		put(t, path, []byte(bad))
		if _, err := Install(base, path); err == nil {
			t.Fatalf("accepted %s", bad)
		}
		current(func(r Release) {
			if r.Dir != first {
				t.Fatal("failed upgrade became active")
			}
		})
	}
	pack(t, source, "app", "2.0.0")
	put(t, path, []byte(profile))
	if _, err := Install(base, path); err != nil {
		t.Fatal(err)
	}
	current(func(r Release) {
		if r.Dir == first || r.Home != home {
			t.Fatal("wrong generation")
		}
		data, err := r.Export()
		if err != nil || bytes.Contains(data, []byte("PRIVATE")) || bytes.Contains(data, []byte("SECRET")) || !bytes.Contains(data, []byte("visible")) {
			t.Fatal(err, string(data))
		}
		if r.Import([]byte(`{"id":"studio","extension_values":{"app":{"color":"unsafe"}}}`)) == nil {
			t.Fatal("accepted arbitrary value")
		}
		if err = r.Import([]byte(`{"id":"studio","extension_values":{"app":{"color":"blue","visible":false}}}`)); err != nil {
			t.Fatal(err)
		}
		_, v, err := readValues(r.ConfigPath())
		if err != nil || v["app"]["color"] != "blue" || v["app"]["visible"] != false || v["app"]["token"] != "SECRET" || v["app"]["show"] != nil {
			t.Fatal(v, err)
		}
	})
	if err := Rollback(base, "studio"); err != nil {
		t.Fatal(err)
	}
	current(func(r Release) {
		_, v, err := readValues(r.ConfigPath())
		if err != nil || r.Dir != first || v["app"]["show"] != true {
			t.Fatal(v, err)
		}
		put(t, filepath.Join(r.Dir, "extensions", "lib.json"), []byte("{}"))
	})
	if WithActive(base, "studio", func(Release) error { return nil }) == nil {
		t.Fatal("accepted corrupt package")
	}
}

func TestProductSource(t *testing.T) {
	dir := t.TempDir()
	if _, err := Install(dir, "product.json"); err == nil {
		t.Fatal("relative source")
	}
	for _, bad := range []string{`"extensions":["../bad"]`, `"branding":{"icon":"../private.png"}`, `"defaults":{"mode":"bypass"}`, `"permissions":["tools.execute"]`} {
		path := filepath.Join(dir, "product.json")
		put(t, path, []byte(`{"id":"studio","name":"Studio",`+bad+"}"))
		if _, err := Install(dir, path); err == nil {
			t.Fatal(bad)
		}
	}
}
