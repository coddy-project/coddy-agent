//go:build desktop

package shell

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type testWindowHost struct {
	*blockingResizeWindow
	child *WindowTarget
	bound bool
}

const childID = "0123456789abcdef0123456789abcdef"

func (h *testWindowHost) TargetWindow(id string, bind bool) *WindowTarget {
	if id != childID {
		return nil
	}
	h.bound = h.bound || bind
	if !h.bound {
		return nil
	}
	return h.child
}

func TestWindowTargetDoesNotDriveMain(t *testing.T) {
	host := &testWindowHost{blockingResizeWindow: newBlockingResizeWindow(), child: &WindowTarget{WindowControl: newBlockingResizeWindow()}}
	h := Handler(host)
	request := func(query, action, site string) int {
		method := http.MethodPost
		if action == "" {
			method = http.MethodGet
		}
		r := httptest.NewRequest(method, "/desktop/window"+query, strings.NewReader(`{"action":"`+action+`"}`))
		r.Header.Set("Sec-Fetch-Site", site)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	q := "?window=" + childID
	if request(q, "", "cross-site") != 403 || host.bound {
		t.Fatal("foreign page bound a window")
	}
	for _, query := range []string{q, "?window=", "?window=unknown", q + "&window=", "?window=%zz"} {
		if got := request(query, "close", "same-origin"); got < 400 {
			t.Errorf("unbound target %q answered %d", query, got)
		}
	}
	if request(q, "", "same-origin") != 200 || !host.bound {
		t.Fatal("could not bind child window")
	}
	for _, step := range []struct {
		query, action string
		status        int
	}{
		{q, "move-begin", 204}, {"", "move-by", 409}, {q, "move-by", 204}, {q, "move-end", 204}, {q, "move-by", 409},
		{"", "resize-begin", 204}, {q, "move-by", 409}, {q, "undecorate", 204},
	} {
		if code := request(step.query, step.action, "same-origin"); code != step.status {
			t.Errorf("%s %s: got %d, want %d", step.query, step.action, code, step.status)
		}
	}
}

type nativeResizeWindow struct {
	*blockingResizeWindow
	edge string
}

func (w *nativeResizeWindow) TryNativeResize(edge string) bool {
	w.edge = edge
	return edge == "nw"
}

func TestNativeResizeOwnsTheGesture(t *testing.T) {
	win := &nativeResizeWindow{blockingResizeWindow: newBlockingResizeWindow()}
	close(win.release)
	h := Handler(win)
	request := func(action, edge string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/desktop/window", strings.NewReader(`{"action":"`+action+`","direction":"`+edge+`"}`))
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := request("resize-begin", "se"); w.Code != 204 || w.Header().Get("X-Coddy-Resize") != "" {
		t.Fatalf("fallback: %d %v", w.Code, w.Header())
	}
	if w := request("resize-begin", "nw"); w.Code != 204 || win.edge != "nw" || w.Header().Get("X-Coddy-Resize") != "native" {
		t.Fatalf("native resize: %d %v edge %q", w.Code, w.Header(), win.edge)
	}
	if w := request("resize-by", "nw"); w.Code != http.StatusConflict {
		t.Fatalf("late resize reached the window: %d", w.Code)
	}
}

type canvasWindow struct {
	*blockingResizeWindow
	colors []uint32
}

func (w *canvasWindow) SetCanvasBackground(rgb uint32) error {
	w.colors = append(w.colors, rgb)
	return nil
}

func TestCanvasBackgroundIsAddressedAndOpaque(t *testing.T) {
	child := &canvasWindow{blockingResizeWindow: newBlockingResizeWindow()}
	h := Handler(&testWindowHost{blockingResizeWindow: newBlockingResizeWindow(), bound: true, child: &WindowTarget{WindowControl: child}})
	for _, tc := range []struct {
		color  string
		status int
	}{{"#0b0B0c", 204}, {"#00000000", 400}, {"transparent", 400}, {"#ffzzff", 400}, {"", 400}} {
		r := httptest.NewRequest(http.MethodPost, "/desktop/window?window="+childID, strings.NewReader(`{"action":"canvas-background","color":"`+tc.color+`"}`))
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%q: %d, want %d", tc.color, w.Code, tc.status)
		}
	}
	if len(child.colors) != 1 || child.colors[0] != 0x0b0b0c {
		t.Errorf("applied colors: %v", child.colors)
	}
}
