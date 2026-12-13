//go:build http

package httpserver

import (
	"net/http"
	"strings"
	"testing"
)

// The title model sees the words of a first message and nothing it carries: an
// image sent with "What is in this picture?" never reaches it. The prompt says
// so, and tells it to name the request rather than answer it.
func TestCoddyDescribeTellsTheModelItNamesTheRequestWithoutItsAttachments(t *testing.T) {
	model := &scriptedTitleModel{reply: "What the picture shows\ntags: images"}
	ts, _, _ := describeServer(t, model)
	status, short, _ := postDescribe(t, ts, "What is in this picture?", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if short != "What the picture shows" {
		t.Fatalf("short = %q", short)
	}
	if !strings.Contains(model.system, "You see only the words of the message: images, files and other attachments sent with it are not shown to you.") {
		t.Fatalf("the title prompt does not say the attachments are not shown:\n%s", model.system)
	}
}

// A model that answers the message, or refuses it for want of the image, has
// not named the chat: the title falls back to the user's own words, and the
// tags it did give are kept.
func TestCoddyDescribeAnswerOrRefusalFallsBackToTheUsersWords(t *testing.T) {
	model := &scriptedTitleModel{reply: "No image has been provided in your message, so I'm unable to describe it.\ntags: images"}
	ts, _, _ := describeServer(t, model)
	status, short, tags := postDescribe(t, ts, "What is in this picture?", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if short != "What is in this picture?" {
		t.Fatalf("short = %q, want the user's words", short)
	}
	if len(tags) != 1 || tags[0] != "images" {
		t.Fatalf("tags = %v", tags)
	}
}
