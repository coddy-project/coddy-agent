package messenger

import (
	"context"
	"encoding/json"
	"testing"
)

type noticeRecorder struct {
	blockingAdapter
	got NoticeRequest
}

func (r *noticeRecorder) Notice(_ context.Context, _ *Client, n NoticeRequest) (SendResponse, error) {
	r.got = n
	return SendResponse{MessageKey: n.Key}, nil
}

func TestDispatchNotice(t *testing.T) {
	raw := []byte(`{"operation":"channel.notice","payload":{"conversation":"inbox","key":"r/1","text":"done","title":"Daily","kind":"scheduler.report","idempotency_key":"r","attachments":[{"key":"file","name":"report.csv","mime":"text/csv"}]}}`)
	r := &noticeRecorder{}
	data := dispatch(func() Adapter { return r }, raw, t.Context())
	var resp struct {
		OK bool `json:"ok"`
		SendResponse
	}
	if json.Unmarshal(data, &resp) != nil || !resp.OK || resp.MessageKey != "r/1" || r.got.Text != "done" || r.got.Title != "Daily" || r.got.Kind != "scheduler.report" || r.got.IdempotencyKey != "r" || len(r.got.Attachments) != 1 || r.got.Attachments[0].Name != "report.csv" {
		t.Fatalf("%s, %+v", data, r.got)
	}
	data = dispatch(func() Adapter { return &blockingAdapter{} }, raw, t.Context())
	if json.Unmarshal(data, &resp) != nil || resp.OK {
		t.Fatalf("missing adapter accepted notice: %s", data)
	}
}
