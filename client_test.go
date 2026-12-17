package astronode

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// recorder captures every request a test server sees.
type recorder struct {
	mu   sync.Mutex
	reqs []*http.Request
	body []string
}

func (r *recorder) add(req *http.Request) {
	b, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs = append(r.reqs, req)
	r.body = append(r.body, string(b))
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reqs)
}

// newTest returns a client against handler whose sleeps are recorded, not slept.
func newTest(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, n int)) (*Client, *recorder, *[]time.Duration) {
	t.Helper()
	rec := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add(r)
		handler(w, r, rec.count())
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(Config{APIKey: "aie_test_key", BaseURL: srv.URL + "/"})
	if err != nil {
		t.Fatal(err)
	}
	var sleeps []time.Duration
	c.sleep = func(ctx context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		return ctx.Err()
	}
	return c, rec, &sleeps
}

func ok(w http.ResponseWriter, data string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"request_id":"req_1","data":`+data+`,"interpretation":null,"meta":{"engine_version":"1.6.0"}}`)
}

func errEnv(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, `{"request_id":"req_err","error":{"code":"`+code+`","message":"nope","details":[{"path":"date"}]}}`)
}

func TestNewClientRequiresKeyAndBaseURL(t *testing.T) {
	if _, err := NewClient(Config{BaseURL: DefaultBaseURL}); err == nil {
		t.Fatal("expected an error without APIKey")
	}
	if _, err := NewClient(Config{APIKey: "k"}); err == nil {
		t.Fatal("expected an error without BaseURL")
	}
}

func TestHeadersBodyAndEnvelope(t *testing.T) {
	c, rec, _ := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) { ok(w, `{"ascendant":{"sign":"Leo"}}`) })
	c.headers = map[string]string{"X-Team": "astro"}
	res, err := c.Charts.Birth(context.Background(), map[string]any{"date": "1990-06-15", "lat": 28.6})
	if err != nil {
		t.Fatal(err)
	}
	req := rec.reqs[0]
	checks := map[string]string{
		"Authorization": "Bearer aie_test_key",
		"Accept":        "application/json",
		"Content-Type":  "application/json",
		"X-Sdk":         "astronode-api-client-go/" + Version,
		"User-Agent":    "astronode-api-client-go/" + Version,
		"X-Team":        "astro",
	}
	for k, want := range checks {
		if got := req.Header.Get(k); got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}
	if req.Method != "POST" || req.URL.Path != "/v1/charts/birth" {
		t.Errorf("got %s %s", req.Method, req.URL.Path)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(rec.body[0]), &sent); err != nil || sent["date"] != "1990-06-15" {
		t.Errorf("body = %s", rec.body[0])
	}
	if res.RequestID != "req_1" || res.StatusCode != 200 || string(res.Interpretation) != "null" {
		t.Errorf("envelope = %+v", res)
	}
	var chart struct {
		Ascendant struct{ Sign string } `json:"ascendant"`
	}
	if err := res.Decode(&chart); err != nil || chart.Ascendant.Sign != "Leo" {
		t.Errorf("Decode = %+v, %v", chart, err)
	}
}

func TestGetSendsNoBodyOrContentType(t *testing.T) {
	c, rec, _ := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) { ok(w, `{"status":"ok"}`) })
	if _, err := c.Meta.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rec.reqs[0].Method != "GET" || rec.body[0] != "" || rec.reqs[0].Header.Get("Content-Type") != "" {
		t.Errorf("GET sent %q with content-type %q", rec.body[0], rec.reqs[0].Header.Get("Content-Type"))
	}
}

func TestPathAndQueryEncoding(t *testing.T) {
	c, rec, _ := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) { ok(w, `{}`) })
	ctx := context.Background()
	if _, err := c.Western.ChineseForecast(ctx, "Horse", "2026"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Horoscope.Daily(ctx, "Ar/ies ?#", WithQuery("date", "2026-12-17"), WithQuery("language", "hi")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Meta.Ayanamsa(ctx, WithQuery("at", "2026-12-17T06:00:00+05:30")); err != nil {
		t.Fatal(err)
	}
	if got := rec.reqs[0].URL.EscapedPath(); got != "/v1/western/chinese/forecast/Horse/2026" {
		t.Errorf("forecast path = %s", got)
	}
	if got := rec.reqs[1].URL.EscapedPath(); got != "/v1/horoscope/daily/Ar%2Fies%20%3F%23" {
		t.Errorf("escaped sign path = %s", got)
	}
	if q := rec.reqs[1].URL.Query(); q.Get("date") != "2026-12-17" || q.Get("language") != "hi" {
		t.Errorf("query = %v", q)
	}
	if got := rec.reqs[2].URL.Query().Get("at"); got != "2026-12-17T06:00:00+05:30" {
		t.Errorf("at = %q (raw %s)", got, rec.reqs[2].URL.RawQuery)
	}
}

func TestIdempotencyKeyAndPerCallHeader(t *testing.T) {
	c, rec, _ := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) { ok(w, `{}`) })
	if _, err := c.Charts.Batch(context.Background(), map[string]any{"births": []any{}},
		WithIdempotencyKey("batch-42"), WithHeader("X-Trace", "t1")); err != nil {
		t.Fatal(err)
	}
	if rec.reqs[0].Header.Get("Idempotency-Key") != "batch-42" || rec.reqs[0].Header.Get("X-Trace") != "t1" {
		t.Errorf("headers = %v", rec.reqs[0].Header)
	}
}

func TestRetriesHonourRetryAfterSeconds(t *testing.T) {
	c, rec, sleeps := newTest(t, func(w http.ResponseWriter, r *http.Request, n int) {
		if n == 1 {
			w.Header().Set("Retry-After", "3")
			errEnv(w, 429, "RATE_LIMITED")
			return
		}
		ok(w, `{}`)
	})
	if _, err := c.Charts.Birth(context.Background(), map[string]any{}, WithIdempotencyKey("k1")); err != nil {
		t.Fatal(err)
	}
	if rec.count() != 2 || len(*sleeps) != 1 || (*sleeps)[0] != 3*time.Second {
		t.Fatalf("calls=%d sleeps=%v", rec.count(), *sleeps)
	}
	if rec.body[0] != rec.body[1] || rec.reqs[1].Header.Get("Idempotency-Key") != "k1" {
		t.Error("the retry must resend the same body and idempotency key")
	}
}

func TestRetryAfterHTTPDateAndRateLimitReset(t *testing.T) {
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	h := http.Header{}
	h.Set("Retry-After", now.Add(5*time.Second).Format(http.TimeFormat))
	if d, ok := retryAfter(h, now); !ok || d != 5*time.Second {
		t.Errorf("http-date = %v %v", d, ok)
	}
	h = http.Header{}
	h.Set("x-ratelimit-reset", strconv.FormatInt(now.Add(7*time.Second).Unix(), 10))
	if d, ok := retryAfter(h, now); !ok || d != 7*time.Second {
		t.Errorf("epoch reset = %v %v", d, ok)
	}
	h = http.Header{}
	h.Set("x-ratelimit-reset", "2")
	if d, ok := retryAfter(h, now); !ok || d != 2*time.Second {
		t.Errorf("delta reset = %v %v", d, ok)
	}
	h = http.Header{}
	h.Set("x-ratelimit-reset", strconv.FormatInt(now.Add(-time.Second).Unix(), 10))
	if _, ok := retryAfter(h, now); ok {
		t.Error("a reset in the past is no hint")
	}
	if _, ok := retryAfter(http.Header{}, now); ok {
		t.Error("no headers, no hint")
	}
}

func TestBackoffWithoutHintThenGivesUp(t *testing.T) {
	c, rec, sleeps := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) { errEnv(w, 503, "UNAVAILABLE") })
	_, err := c.Charts.Birth(context.Background(), map[string]any{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 503 || apiErr.Code != "UNAVAILABLE" {
		t.Fatalf("err = %v", err)
	}
	if rec.count() != 3 || len(*sleeps) != 2 {
		t.Fatalf("calls=%d sleeps=%v (want 3 calls, 2 sleeps)", rec.count(), *sleeps)
	}
	s1, s2 := (*sleeps)[0], (*sleeps)[1]
	if s1 < 250*time.Millisecond || s1 > 325*time.Millisecond || s2 < 500*time.Millisecond || s2 > 650*time.Millisecond {
		t.Errorf("backoff = %v, %v (want 250-325ms, 500-650ms)", s1, s2)
	}
	if b := backoff(10); b != 10*time.Second {
		t.Errorf("backoff cap = %v", b)
	}
}

func TestNoRetryOnClientErrorsAndMaxRetries(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 409, 422} {
		c, rec, _ := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) { errEnv(w, status, "X") })
		_, _ = c.Charts.Birth(context.Background(), map[string]any{})
		if rec.count() != 1 {
			t.Errorf("status %d was retried (%d calls)", status, rec.count())
		}
	}
	for _, status := range []int{429, 500, 502, 504} {
		c, rec, _ := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) { errEnv(w, status, "X") })
		_, _ = c.Charts.Birth(context.Background(), map[string]any{}, WithMaxRetries(0))
		if rec.count() != 1 {
			t.Errorf("WithMaxRetries(0): status %d sent %d calls", status, rec.count())
		}
		c2, rec2, _ := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) { errEnv(w, status, "X") })
		_, _ = c2.Charts.Birth(context.Background(), map[string]any{})
		if rec2.count() != 3 {
			t.Errorf("status %d: %d calls, want 3", status, rec2.count())
		}
	}
	c, err := NewClient(Config{APIKey: "k", BaseURL: "http://x", MaxRetries: Int(0)})
	if err != nil || c.maxRetries != 0 {
		t.Errorf("Config.MaxRetries(0) = %d", c.maxRetries)
	}
}

func TestErrorMapping(t *testing.T) {
	c, _, _ := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Retry-After", "60")
		errEnv(w, 429, "QUOTA_EXCEEDED")
	})
	_, err := c.Charts.Birth(context.Background(), map[string]any{}, WithMaxRetries(0))
	var e *APIError
	if !errors.As(err, &e) {
		t.Fatalf("err = %T %v", err, err)
	}
	if e.Code != "QUOTA_EXCEEDED" || e.RequestID != "req_err" || e.Message != "nope" ||
		!e.IsRateLimited() || e.IsAuthError() || !e.HasRetryAfter || e.RetryAfter != time.Minute ||
		string(e.Details) != `[{"path":"date"}]` || e.Error() != "[429 QUOTA_EXCEEDED] nope" {
		t.Errorf("APIError = %+v", e)
	}

	c, _, _ = newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) { errEnv(w, 400, "VALIDATION_ERROR") })
	_, err = c.Charts.Birth(context.Background(), map[string]any{})
	if !errors.As(err, &e) || !e.IsValidationError() {
		t.Errorf("validation = %v", err)
	}
	c, _, _ = newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) { errEnv(w, 401, "UNAUTHORIZED") })
	_, err = c.Meta.Usage(context.Background())
	if !errors.As(err, &e) || !e.IsAuthError() {
		t.Errorf("auth = %v", err)
	}

	// Not the envelope: HTTP_<status> and the start of the body.
	c, _, _ = newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.WriteHeader(418)
		_, _ = io.WriteString(w, "<html>"+strings.Repeat("x", 400))
	})
	_, err = c.Meta.Health(context.Background())
	if !errors.As(err, &e) || e.Code != "HTTP_418" || len(e.Message) != 300 || e.Details != nil {
		t.Errorf("non-envelope = %+v", e)
	}
	c, _, _ = newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) { w.WriteHeader(404) })
	_, err = c.Meta.Health(context.Background())
	if !errors.As(err, &e) || e.Code != "HTTP_404" || e.Message != "Not Found" {
		t.Errorf("empty body = %+v", e)
	}
}

func TestTimeoutIsRetriedThenTimeoutError(t *testing.T) {
	c, rec, sleeps := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	_, err := c.Meta.Health(context.Background(), WithTimeout(30*time.Millisecond), WithMaxRetries(1))
	var te *TimeoutError
	if !errors.As(err, &te) || te.Timeout != 30*time.Millisecond {
		t.Fatalf("err = %T %v", err, err)
	}
	if rec.count() != 2 || len(*sleeps) != 1 {
		t.Errorf("calls=%d sleeps=%d", rec.count(), len(*sleeps))
	}
}

func TestConnectionErrorAfterRetries(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens any more
	c, _ := NewClient(Config{APIKey: "k", BaseURL: url, MaxRetries: Int(1)})
	var n int
	c.sleep = func(ctx context.Context, d time.Duration) error { n++; return nil }
	_, err := c.Charts.Birth(context.Background(), map[string]any{})
	var ce *ConnectionError
	if !errors.As(err, &ce) || ce.Path != "/v1/charts/birth" || n != 1 {
		t.Fatalf("err = %T %v, sleeps %d", err, err, n)
	}
}

func TestCancelledContextIsNotRetried(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c, rec, _ := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		cancel()
		<-r.Context().Done()
	})
	_, err := c.Meta.Health(ctx)
	if !errors.Is(err, context.Canceled) || rec.count() != 1 {
		t.Fatalf("err = %v, calls %d", err, rec.count())
	}
}

func TestDoEscapeHatchAndNonEnvelopeBody(t *testing.T) {
	c, rec, _ := newTest(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if r.URL.Path == "/v1/openapi.json" {
			_, _ = io.WriteString(w, `{"openapi":"3.1.0"}`)
			return
		}
		if r.Method == "DELETE" {
			w.WriteHeader(204)
			return
		}
		ok(w, `[1,2]`)
	})
	res, err := c.Do(context.Background(), "post", "/v1/future-endpoint?x=1", map[string]int{"n": 1})
	if err != nil || rec.reqs[0].Method != "POST" || rec.reqs[0].URL.RawQuery != "x=1" || string(res.Data) != "[1,2]" {
		t.Fatalf("Do = %+v %v", res, err)
	}
	spec, err := c.Do(context.Background(), "GET", "/v1/openapi.json", nil)
	if err != nil || string(spec.Body) != `{"openapi":"3.1.0"}` || spec.Data != nil {
		t.Errorf("non-envelope = %+v %v", spec, err)
	}
	none, err := c.Do(context.Background(), "DELETE", "/v1/thing", nil)
	if err != nil || none.StatusCode != 204 || none.Decode(&struct{}{}) == nil {
		t.Errorf("204 = %+v %v", none, err)
	}
}

func TestEveryServiceIsWired(t *testing.T) {
	c, err := NewClient(Config{APIKey: "k", BaseURL: DefaultBaseURL})
	if err != nil {
		t.Fatal(err)
	}
	if c.Charts == nil || c.Charts.c != c || c.Western == nil || c.KP == nil || c.LalKitab == nil || c.Meta == nil {
		t.Error("services not wired")
	}
}
