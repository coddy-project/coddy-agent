//go:build http

package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

func TestWorkspaceViewerFeature(t *testing.T) {
	suite := godog.TestSuite{
		Name:    "workspace-viewer",
		Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/workspace_viewer.feature"}, TestingT: t, Strict: true},
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			s := &sessionChangesState{}
			var data []byte
			var status int
			var media string
			var editingSnapshot map[string]any
			sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) { return ctx, s.reset() })
			sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
				s.close()
				return ctx, nil
			})
			request := func(method, path, body string, headers map[string]string) error {
				req, err := http.NewRequest(method, s.ts.URL+"/coddy/sessions/"+s.sessionID+"/workspace/"+path, strings.NewReader(body))
				if err != nil {
					return err
				}
				for key, value := range headers {
					req.Header.Set(key, value)
				}
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					return err
				}
				defer func() { _ = res.Body.Close() }()
				status = res.StatusCode
				data, err = io.ReadAll(res.Body)
				return err
			}
			sc.Step(`^a file viewer server with a workspace$`, s.startServer)
			entryRequest := func(action, kind, path, newName string) error {
				body, err := json.Marshal(map[string]string{"action": action, "kind": kind, "path_rel": path, "new_name": newName})
				if err != nil {
					return err
				}
				if err = request("POST", "entry", string(body), nil); err != nil {
					return err
				}
				if status != 200 {
					return fmt.Errorf("entry status %d: %s", status, data)
				}
				return nil
			}
			sc.Step(`^I create a workspace (directory|file) "([^"]+)"$`, func(kind, path string) error { return entryRequest("create", kind, path, "") })
			sc.Step(`^I rename workspace file "([^"]+)" to "([^"]+)"$`, func(path, name string) error {
				if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
					return godog.ErrSkip
				}
				return entryRequest("rename", "file", path, name)
			})
			sc.Step(`^I delete workspace (directory|file) "([^"]+)"$`, func(kind, path string) error { return entryRequest("delete", kind, path, "") })
			sc.Step(`^the workspace entry "([^"]+)" is absent$`, func(path string) error {
				_, err := os.Lstat(filepath.Join(s.workspace, filepath.FromSlash(path)))
				if os.IsNotExist(err) {
					return nil
				}
				return fmt.Errorf("entry exists or cannot be checked: %v", err)
			})
			sc.Step(`^a workspace file "([^"]+)" containing "([^"]*)"$`, func(path, content string) error {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(s.workspace, path)), 0o755); err != nil {
					return err
				}
				return s.workspaceContains(path, content)
			})
			sc.Step(`^I browse the directory "([^"]+)"$`, func(path string) error { return request("GET", "tree?path_rel="+url.QueryEscape(path), "", nil) })
			sc.Step(`^the directory lists the file "([^"]+)"$`, func(name string) error {
				var tree struct {
					Entries []workspaceEntry `json:"entries"`
				}
				if status != 200 {
					return fmt.Errorf("tree status %d: %s", status, data)
				}
				if err := json.Unmarshal(data, &tree); err != nil {
					return err
				}
				if len(tree.Entries) != 1 || tree.Entries[0].Name != name || tree.Entries[0].Kind != "file" {
					return fmt.Errorf("unexpected tree: %s", data)
				}
				return nil
			})
			sc.Step(`^the directory lists "([^"]+)" in that order$`, func(want string) error {
				var tree struct {
					Entries []workspaceEntry `json:"entries"`
				}
				if status != 200 {
					return fmt.Errorf("tree status %d: %s", status, data)
				}
				if err := json.Unmarshal(data, &tree); err != nil {
					return err
				}
				names := make([]string, 0, len(tree.Entries))
				for _, e := range tree.Entries {
					names = append(names, e.Name)
				}
				if got := strings.Join(names, ", "); got != want {
					return fmt.Errorf("directory lists %q, want %q", got, want)
				}
				return nil
			})
			sc.Step(`^I ask which of "([^"]+)" are in the workspace$`, func(list string) error {
				paths := strings.Split(list, ", ")
				body, err := json.Marshal(map[string][]string{"paths": paths})
				if err != nil {
					return err
				}
				return request("POST", "stat", string(body), map[string]string{"Content-Type": "application/json"})
			})
			sc.Step(`^"([^"]+)" is a file, "([^"]+)" is a directory and "([^"]+)" is not there$`, func(file, dir, missing string) error {
				var stat struct {
					Entries []struct {
						Path string `json:"path_rel"`
						Kind string `json:"kind"`
					} `json:"entries"`
				}
				if status != 200 {
					return fmt.Errorf("stat status %d: %s", status, data)
				}
				if err := json.Unmarshal(data, &stat); err != nil {
					return err
				}
				kinds := map[string]string{}
				for _, e := range stat.Entries {
					kinds[e.Path] = e.Kind
				}
				if kinds[file] != "file" || kinds[dir] != "directory" || len(kinds) != 2 {
					return fmt.Errorf("unexpected stat: %s", data)
				}
				if _, ok := kinds[missing]; ok {
					return fmt.Errorf("%q reported although it does not exist: %s", missing, data)
				}
				return nil
			})
			sc.Step(`^a large workspace text file$`, func() error { return s.workspaceContains("large.txt", strings.Repeat("hello world\n", 100000)) })
			sc.Step(`^I read the large file from line offset (\d+)$`, func(offset int) error {
				return request("GET", fmt.Sprintf("text?path_rel=large.txt&offset=%d&max_lines=1", offset), "", nil)
			})
			sc.Step(`^the next line offset is (\d+) and more lines remain$`, func(offset int) error {
				var page struct {
					Next int  `json:"next_offset"`
					More bool `json:"has_more"`
				}
				if status != 200 {
					return fmt.Errorf("text status %d: %s", status, data)
				}
				if err := json.Unmarshal(data, &page); err != nil {
					return err
				}
				if page.Next != offset || !page.More {
					return fmt.Errorf("unexpected page: %s", data)
				}
				return nil
			})
			sc.Step(`^I read the file "([^"]+)" whole for editing$`, func(path string) error {
				if err := request("GET", "text?path_rel="+url.QueryEscape(path)+"&whole=1", "", nil); err != nil {
					return err
				}
				if status != 200 {
					return fmt.Errorf("whole read status %d: %s", status, data)
				}
				return json.Unmarshal(data, &editingSnapshot)
			})
			sc.Step(`^I save the file "([^"]+)" as "([^"]*)" using that snapshot$`, func(path, content string) error {
				if editingSnapshot == nil {
					return fmt.Errorf("no editing snapshot")
				}
				body, err := json.Marshal(map[string]any{
					"path_rel":      path,
					"content":       gherkinText(content),
					"edit_etag":     editingSnapshot["edit_etag"],
					"newline":       editingSnapshot["newline"],
					"bom":           editingSnapshot["bom"],
					"final_newline": editingSnapshot["final_newline"],
				})
				if err != nil {
					return err
				}
				if err := request("PUT", "text", string(body), map[string]string{"Content-Type": "application/json"}); err != nil {
					return err
				}
				if status != 200 {
					return fmt.Errorf("save status %d: %s", status, data)
				}
				return nil
			})
			sc.Step(`^the workspace file "([^"]+)" contains "([^"]*)"$`, func(path, want string) error {
				data, err := os.ReadFile(filepath.Join(s.workspace, filepath.FromSlash(path)))
				if err != nil {
					return err
				}
				if string(data) != gherkinText(want) {
					return fmt.Errorf("workspace file contains %q, want %q", data, gherkinText(want))
				}
				return nil
			})
			sc.Step(`^I mint a media URL for "([^"]+)" using API authentication$`, func(path string) error {
				s.srv.SetExtraAuthTokens([]string{"viewer-test-secret"})
				body, err := json.Marshal(map[string]string{"path_rel": path})
				if err != nil {
					return err
				}
				if err := request("POST", "media-token", string(body), map[string]string{"Authorization": "Bearer viewer-test-secret"}); err != nil {
					return err
				}
				if status != 200 {
					return fmt.Errorf("token status %d: %s", status, data)
				}
				var token struct {
					Token string `json:"token"`
				}
				if err := json.Unmarshal(data, &token); err != nil {
					return err
				}
				media = "raw?path_rel=" + url.QueryEscape(path) + "&access_token=" + url.QueryEscape(token.Token)
				return nil
			})
			sc.Step(`^I read the first five bytes using only that URL$`, func() error { return request("GET", media, "", map[string]string{"Range": "bytes=0-4"}) })
			sc.Step(`^the response is a partial range containing "([^"]*)"$`, func(want string) error {
				if status != 206 || string(data) != want {
					return fmt.Errorf("range %d: %s", status, data)
				}
				return nil
			})
		},
	}
	if suite.Run() != 0 {
		t.Fatal("workspace viewer feature suite failed")
	}
}
