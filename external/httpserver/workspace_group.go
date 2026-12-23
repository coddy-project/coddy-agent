//go:build http

package httpserver

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/mcp"
	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/workspace"
)

func (s *Server) coddyWorkspaceGroups(w http.ResponseWriter, _ *http.Request) {
	groups, err := workspace.ListGroups(s.mgr.Cfg().Paths.Home)
	if err != nil {
		http.Error(w, errorJSON(err.Error()), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"groups": groups})
}

func (s *Server) coddyWorkspaceGroup(w http.ResponseWriter, r *http.Request) {
	cwd, ok := s.workspaceContextCWD(w, r)
	if !ok {
		return
	}
	home := s.mgr.Cfg().Paths.Home
	var group workspace.Group
	var err error
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		group, err = workspace.LoadForEdit(home, cwd)
	case http.MethodPut:
		query, queryErr := url.ParseQuery(r.URL.RawQuery)
		if queryErr != nil {
			http.Error(w, errorJSON("invalid workspace group query"), http.StatusBadRequest)
			return
		}
		group, ok = parseWorkspaceGroup(w, r)
		if !ok {
			return
		}
		if expected, guarded := query["expectedRevision"]; guarded {
			replace := query["replace"]
			if len(expected) != 1 || len(replace) > 1 || (len(replace) == 1 && replace[0] != "true" && replace[0] != "false") {
				http.Error(w, errorJSON("invalid workspace group revision guard"), http.StatusBadRequest)
				return
			}
			group, err = workspace.SaveGuarded(home, cwd, group, expected[0], query.Get("replace") == "true")
			var conflict *workspace.RevisionConflict
			if errors.As(err, &conflict) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"message": conflict.Error()}, "current": conflict.Current,
				})
				return
			}
		} else {
			group, err = workspace.Validate(cwd, group)
			if err != nil {
				http.Error(w, errorJSON(err.Error()), http.StatusBadRequest)
				return
			}
			err = workspace.Save(home, cwd, group)
		}
		var invalid *workspace.InvalidDefinition
		if errors.Is(err, workspace.ErrDefinitionTooLarge) || errors.As(err, &invalid) {
			http.Error(w, errorJSON(err.Error()), http.StatusBadRequest)
			return
		}
	case http.MethodDelete:
		err = workspace.Delete(home, cwd)
	}
	if err != nil {
		http.Error(w, errorJSON(err.Error()), http.StatusInternalServerError)
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if ids, present := r.URL.Query()["projectId"]; present {
			if len(ids) != 1 || group.ID == "" || group.ID != ids[0] {
				http.Error(w, errorJSON("workspace project not found"), http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"projectId": ids[0], "path": mcp.TrustWorkspace(cwd), "group": group})
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if group.ID == "" && group.Name == "" && group.Description == "" && len(group.DependsOn) == 0 && len(group.Folders) == 0 {
		_ = json.NewEncoder(w).Encode(map[string][]workspace.Folder{"folders": {}})
		return
	}
	_ = json.NewEncoder(w).Encode(group)
}

func parseWorkspaceGroup(w http.ResponseWriter, r *http.Request) (workspace.Group, bool) {
	var group *workspace.Group
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&group); err != nil || group == nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		http.Error(w, errorJSON("invalid workspace group JSON"), http.StatusBadRequest)
		return workspace.Group{}, false
	}
	group.ID, group.Revision = "", ""
	return *group, true
}

func addSessionWorkspaceGroup(payload map[string]interface{}, st *session.State) {
	if st != nil {
		if tab := st.WorkspaceTab(); tab != nil {
			payload["workspaceTab"] = tab.Key
		}
		if group := st.WorkspaceGroup(); len(group.Folders) != 0 {
			payload["group"] = group
		}
	}
}

// A group is applied against the final session cwd, never in the same request
// as a path or branch operation. Check field presence, including zero values.
func mixedWorkspaceGroupFields(raw json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return true
	}
	for field := range fields {
		switch strings.ToLower(field) {
		case "path", "branch", "worktree", "create":
			return true
		}
	}
	return false
}
