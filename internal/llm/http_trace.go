package llm

import (
	"context"
	"net/http"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EvilFreelancer/coddy-agent/sdk/providerconsent"
	"github.com/EvilFreelancer/coddy-agent/sdk/providertransport"
)

const maxHTTPTraceRequests = 8

type httpTraceKey struct{}
type sdkPreparationKey struct{}

// HTTPRequestTiming contains transport stages only, without request or response content.
// Stage durations are milliseconds from RoundTrip entry, except ConnectionMS,
// which measures connection acquisition, and SDKPrepareMS, which precedes entry.
// Transport retries within one RoundTrip share one record and one SDK preparation
// interval. Connection fields describe the latest acquisition; WroteRequestMS
// describes the latest successful write and stays nil if every write failed.
type HTTPRequestTiming struct {
	StartMS        float64  `json:"start_ms"`
	RequestBytes   int64    `json:"request_bytes"`
	SDKPrepareMS   *float64 `json:"sdk_prepare_ms,omitempty"`
	ConnectionMS   *float64 `json:"connection_ms,omitempty"`
	WroteRequestMS *float64 `json:"wrote_request_ms,omitempty"`
	FirstByteMS    *float64 `json:"first_byte_ms,omitempty"`
	RoundTripMS    float64  `json:"round_trip_ms"`
	StatusCode     int      `json:"status_code"`
	Protocol       string   `json:"protocol"`
	Reused         *bool    `json:"reused,omitempty"`
}

// HTTPTraceSnapshot is an independent copy of a collector's bounded records.
type HTTPTraceSnapshot struct {
	ResponsesEvents        int                 `json:"responses_events,omitempty"`
	LastResponsesEventMS   float64             `json:"last_responses_event_ms,omitempty"`
	LastResponsesEventType string              `json:"last_responses_event_type,omitempty"`
	FirstResponsesEventMS  *float64            `json:"first_responses_event_ms,omitempty"`
	Requests               []HTTPRequestTiming `json:"requests"`
	TotalRequests          int                 `json:"total_requests"`
	DroppedRequests        int                 `json:"dropped_requests"`
}

// HTTPTrace collects HTTP timing metadata for requests carrying its context.
// It is safe for concurrent requests, trace callbacks and snapshots.
type HTTPTrace struct {
	mu                     sync.Mutex
	begin                  time.Time
	requests               []HTTPRequestTiming
	total                  int
	firstResponsesEventMS  *float64
	responsesEvents        int
	lastResponsesEventMS   float64
	lastResponsesEventType string
}

// WithHTTPTrace starts a collector scoped to the returned context.
func WithHTTPTrace(ctx context.Context) (context.Context, *HTTPTrace) {
	trace := &HTTPTrace{begin: time.Now(), requests: make([]HTTPRequestTiming, 0, maxHTTPTraceRequests)}
	return context.WithValue(ctx, httpTraceKey{}, trace), trace
}

// Snapshot returns owned records and optional values that later callbacks cannot change.
func (t *HTTPTrace) Snapshot() HTTPTraceSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	records := make([]HTTPRequestTiming, len(t.requests))
	for i, r := range t.requests {
		r.SDKPrepareMS = copyTimingValue(r.SDKPrepareMS)
		r.ConnectionMS = copyTimingValue(r.ConnectionMS)
		r.WroteRequestMS = copyTimingValue(r.WroteRequestMS)
		r.FirstByteMS = copyTimingValue(r.FirstByteMS)
		r.Reused = copyTimingValue(r.Reused)
		records[i] = r
	}
	return HTTPTraceSnapshot{
		Requests: records, TotalRequests: t.total, DroppedRequests: t.total - len(records),
		FirstResponsesEventMS:  copyTimingValue(t.firstResponsesEventMS),
		ResponsesEvents:        t.responsesEvents,
		LastResponsesEventMS:   t.lastResponsesEventMS,
		LastResponsesEventType: t.lastResponsesEventType,
	}
}

// Count decoded events up to the first output, across transport retries.
func (t *HTTPTrace) noteResponsesEvent(kind string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.responsesEvents++
	t.lastResponsesEventMS = timingMS(time.Since(t.begin))
	if t.firstResponsesEventMS == nil {
		t.firstResponsesEventMS = copyTimingValue(&t.lastResponsesEventMS)
	}
	// An arbitrary provider string is not safe to log, even in the type field.
	switch kind {
	case "response.created", "response.queued", "response.in_progress", "response.output_item.added", "response.output_item.done",
		"response.content_part.added", "response.content_part.done", "response.reasoning_summary_part.added", "response.reasoning_summary_part.done",
		"response.reasoning_summary_text.delta", "response.reasoning_summary.delta", "response.reasoning_text.delta", "response.reasoning.delta",
		"response.function_call_arguments.delta", "response.output_text.delta", "response.completed", "response.incomplete", "response.failed", "error":
		t.lastResponsesEventType = kind
	default:
		t.lastResponsesEventType = "unknown"
	}
}

func copyTimingValue[T any](v *T) *T {
	if v == nil {
		return nil
	}
	copy := *v
	return &copy
}

func timingMS(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

type sdkPreparation struct {
	begin   time.Time
	claimed atomic.Bool
}

// withSDKPreparation measures SDK/client preparation, including encoding, not
// pure marshaling. A redirect shares the marker but cannot claim it again.
func withSDKPreparation(ctx context.Context) context.Context {
	if _, ok := ctx.Value(httpTraceKey{}).(*HTTPTrace); !ok {
		return ctx
	}
	return context.WithValue(ctx, sdkPreparationKey{}, &sdkPreparation{begin: time.Now()})
}

type httpTraceTransport struct {
	inner         http.RoundTripper
	modelRequests bool
}

func (t *httpTraceTransport) CloseIdleConnections() {
	if inner, ok := t.inner.(interface{ CloseIdleConnections() }); ok {
		inner.CloseIdleConnections()
	}
}

func (t *httpTraceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Both SDK and account clients pass here, once per attempt and redirect.
	err := providertransport.CheckDestination(req.URL)
	if err == nil {
		err = providerconsent.CheckHTTP(req.URL)
	}
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	resp, err := t.roundTrip(req)
	// WroteRequest can run before HTTP/1.1 flushes its buffered writer.
	// Require a response, even an error status, as evidence of delivery.
	if resp != nil && t.modelRequests {
		if dispatch := modelRequestDispatch(req.Context()); dispatch != nil {
			dispatch()
		}
	}
	if resp != nil && resp.StatusCode >= 300 && resp.StatusCode < 400 {
		if err := providertransport.CheckRedirect(req.URL, resp.Header.Get("Location")); err != nil {
			if resp.Body != nil {
				_ = resp.Body.Close()
			}
			return nil, err
		}
	}
	return resp, err
}

func (t *httpTraceTransport) roundTrip(req *http.Request) (*http.Response, error) {
	collector, ok := req.Context().Value(httpTraceKey{}).(*HTTPTrace)
	if !ok {
		return t.inner.RoundTrip(req)
	}
	start := time.Now()
	collector.mu.Lock()
	collector.total++
	if len(collector.requests) >= maxHTTPTraceRequests {
		collector.mu.Unlock()
		return t.inner.RoundTrip(req)
	}
	index := len(collector.requests)
	record := HTTPRequestTiming{StartMS: timingMS(start.Sub(collector.begin)), RequestBytes: req.ContentLength}
	if prep, ok := req.Context().Value(sdkPreparationKey{}).(*sdkPreparation); ok && prep.claimed.CompareAndSwap(false, true) {
		ms := timingMS(start.Sub(prep.begin))
		record.SDKPrepareMS = &ms
	}
	collector.requests = append(collector.requests, record)
	collector.mu.Unlock()
	var connectionStart time.Time
	callbacks := &httptrace.ClientTrace{
		GetConn: func(string) {
			collector.mu.Lock()
			connectionStart = time.Now()
			collector.mu.Unlock()
		},
		GotConn: func(info httptrace.GotConnInfo) {
			collector.mu.Lock()
			defer collector.mu.Unlock()
			r := &collector.requests[index]
			if !connectionStart.IsZero() {
				ms := timingMS(time.Since(connectionStart))
				r.ConnectionMS = &ms
			}
			reused := info.Reused
			r.Reused = &reused
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err != nil {
				return
			}
			collector.mu.Lock()
			defer collector.mu.Unlock()
			ms := timingMS(time.Since(start))
			collector.requests[index].WroteRequestMS = &ms
		},
		GotFirstResponseByte: func() {
			collector.mu.Lock()
			defer collector.mu.Unlock()
			r := &collector.requests[index]
			if r.FirstByteMS == nil {
				ms := timingMS(time.Since(start))
				r.FirstByteMS = &ms
			}
		},
	}
	ctx := httptrace.WithClientTrace(req.Context(), callbacks)
	resp, err := t.inner.RoundTrip(req.WithContext(ctx))
	elapsed := timingMS(time.Since(start))
	collector.mu.Lock()
	r := &collector.requests[index]
	r.RoundTripMS = elapsed
	if resp != nil {
		r.StatusCode = resp.StatusCode
		r.Protocol = resp.Proto
	}
	collector.mu.Unlock()
	return resp, err
}
