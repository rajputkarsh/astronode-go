// Package astronode is the official Go client for the AstroNode astrology API.
//
// Two ways to call it:
//
//  1. Named methods, one per API operation, grouped by area and generated
//     from the OpenAPI document (operations_gen.go):
//     client.Charts.Birth(ctx, body), client.Doshas.SadeSati(ctx, body),
//     client.Horoscope.Daily(ctx, "Aries", astronode.WithQuery("date", "2026-12-17")).
//  2. The escape hatch: client.Do(ctx, "POST", "/v1/<any>", body) for anything
//     added to the API after this SDK was built.
//
// Both return the success envelope as a *Response; Response.Decode unmarshals
// its data into your own struct.
//
// Every client sends bearer auth, retries 429/500/502/503/504, timeouts and
// network errors up to MaxRetries times (waiting as long as Retry-After or
// x-ratelimit-reset asks, else exponential backoff with jitter), and maps the
// error envelope to *APIError.
package astronode

//go:generate go run ./internal/gen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the production API.
const DefaultBaseURL = "https://api.astronode.dev"

const (
	defaultTimeout    = 30 * time.Second
	defaultMaxRetries = 2
)

// Config configures a Client. APIKey and BaseURL are required.
type Config struct {
	APIKey  string
	BaseURL string // e.g. astronode.DefaultBaseURL
	// Timeout per attempt; 0 means 30s.
	Timeout time.Duration
	// MaxRetries after the first attempt; nil means 2. Use astronode.Int(0)
	// to turn retries off.
	MaxRetries *int
	// Headers are sent on every request (after the SDK's own).
	Headers map[string]string
	// HTTPClient to send with; nil means a new &http.Client{}. Its own
	// Timeout, if any, also applies.
	HTTPClient *http.Client
}

// Int returns a pointer to n, for Config.MaxRetries.
func Int(n int) *int { return &n }

// Client calls the AstroNode API. It is safe for concurrent use.
type Client struct {
	apiKey     string
	baseURL    string
	timeout    time.Duration
	maxRetries int
	headers    map[string]string
	http       *http.Client
	sleep      func(ctx context.Context, d time.Duration) error // replaced in tests

	services
}

// NewClient builds a Client.
func NewClient(cfg Config) (*Client, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("astronode: APIKey is required")
	}
	if cfg.BaseURL == "" {
		return nil, errors.New("astronode: BaseURL is required (astronode.DefaultBaseURL for production)")
	}
	c := &Client{
		apiKey:     cfg.APIKey,
		baseURL:    strings.TrimRight(cfg.BaseURL, "/"),
		timeout:    cfg.Timeout,
		maxRetries: defaultMaxRetries,
		headers:    cfg.Headers,
		http:       cfg.HTTPClient,
		sleep:      sleepCtx,
	}
	if c.timeout <= 0 {
		c.timeout = defaultTimeout
	}
	if cfg.MaxRetries != nil {
		c.maxRetries = max(0, *cfg.MaxRetries)
	}
	if c.http == nil {
		c.http = &http.Client{}
	}
	c.wire()
	return c, nil
}

// Response is the success envelope {"request_id", "data", "interpretation", "meta"}.
type Response struct {
	RequestID string `json:"request_id"`
	// Data is the result, undecoded; see Decode.
	Data json.RawMessage `json:"data"`
	// Interpretation is null unless the request asked for one.
	Interpretation json.RawMessage `json:"interpretation"`
	Meta           json.RawMessage `json:"meta"`

	// StatusCode and Header are the HTTP response's.
	StatusCode int         `json:"-"`
	Header     http.Header `json:"-"`
	// Body is the raw response body - the whole document for endpoints that
	// do not answer with the envelope (e.g. GET /v1/openapi.json).
	Body []byte `json:"-"`
}

// Decode unmarshals Data into v.
func (r *Response) Decode(v any) error {
	if len(r.Data) == 0 {
		return errors.New("astronode: response has no data")
	}
	return json.Unmarshal(r.Data, v)
}

// RequestOption adjusts a single call.
type RequestOption func(*requestOptions)

type requestOptions struct {
	query      url.Values
	headers    map[string]string
	timeout    time.Duration
	maxRetries *int
}

// WithQuery adds a query-string parameter (e.g. "date" on the horoscope
// endpoints, "at" on GET /v1/ayanamsa).
func WithQuery(key, value string) RequestOption {
	return func(o *requestOptions) {
		if o.query == nil {
			o.query = url.Values{}
		}
		o.query.Set(key, value)
	}
}

// WithIdempotencyKey sends Idempotency-Key, so a retried or repeated request
// is answered once and replayed rather than run (and counted) twice.
func WithIdempotencyKey(key string) RequestOption {
	return WithHeader("Idempotency-Key", key)
}

// WithHeader sets a header on this call only.
func WithHeader(key, value string) RequestOption {
	return func(o *requestOptions) {
		if o.headers == nil {
			o.headers = map[string]string{}
		}
		o.headers[key] = value
	}
}

// WithTimeout overrides the per-attempt timeout for this call.
func WithTimeout(d time.Duration) RequestOption {
	return func(o *requestOptions) { o.timeout = d }
}

// WithMaxRetries overrides the retry count for this call.
func WithMaxRetries(n int) RequestOption {
	return func(o *requestOptions) { o.maxRetries = &n }
}

// Do calls any endpoint. body is JSON-encoded when non-nil; path may contain
// a query string. It returns the decoded envelope, or an *APIError,
// *ConnectionError, *TimeoutError, or the context's error.
func (c *Client) Do(ctx context.Context, method, path string, body any, opts ...RequestOption) (*Response, error) {
	var o requestOptions
	for _, opt := range opts {
		opt(&o)
	}
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	u, err := url.Parse(c.baseURL + path)
	if err != nil {
		return nil, err
	}
	if len(o.query) > 0 {
		q := u.Query()
		for k, vs := range o.query {
			for _, v := range vs {
				q.Set(k, v)
			}
		}
		u.RawQuery = q.Encode()
	}
	timeout := c.timeout
	if o.timeout > 0 {
		timeout = o.timeout
	}
	maxRetries := c.maxRetries
	if o.maxRetries != nil {
		maxRetries = max(0, *o.maxRetries)
	}
	method = strings.ToUpper(method)

	for attempt := 0; ; attempt++ {
		res, raw, sendErr := c.once(ctx, method, u.String(), payload, o.headers, timeout)
		if sendErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if attempt < maxRetries {
				if err := c.sleep(ctx, backoff(attempt+1)); err != nil {
					return nil, err
				}
				continue
			}
			if errors.Is(sendErr, context.DeadlineExceeded) {
				return nil, &TimeoutError{Timeout: timeout}
			}
			return nil, &ConnectionError{Method: method, Path: path, Err: sendErr}
		}
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			out := &Response{StatusCode: res.StatusCode, Header: res.Header, Body: raw}
			if len(raw) > 0 && res.StatusCode != http.StatusNoContent {
				// A non-envelope JSON body (or non-JSON) still returns: Body has it.
				_ = json.Unmarshal(raw, out)
			}
			return out, nil
		}
		if retryable(res.StatusCode) && attempt < maxRetries {
			wait, ok := retryAfter(res.Header, time.Now())
			if !ok {
				wait = backoff(attempt + 1)
			}
			if err := c.sleep(ctx, wait); err != nil {
				return nil, err
			}
			continue
		}
		return nil, toAPIError(res, raw)
	}
}

// once sends a single attempt and reads the whole body.
func (c *Client) once(ctx context.Context, method, rawURL string, payload []byte, extra map[string]string, timeout time.Duration) (*http.Response, []byte, error) {
	actx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var rdr io.Reader
	if payload != nil {
		rdr = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(actx, method, rawURL, rdr)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-sdk", sdkHeader)
	req.Header.Set("User-Agent", sdkHeader)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, nil, err
	}
	return res, raw, nil
}

func retryable(status int) bool {
	switch status {
	case 429, 500, 502, 503, 504:
		return true
	}
	return false
}

// backoff is 250ms * 2^(attempt-1) plus up to 30% jitter, capped at 10s.
func backoff(attempt int) time.Duration {
	base := 250 * math.Pow(2, float64(attempt-1))
	ms := math.Min(base+rand.Float64()*0.3*base, 10_000)
	return time.Duration(ms * float64(time.Millisecond))
}

// retryAfter reads Retry-After (seconds or an HTTP date), else
// x-ratelimit-reset (epoch seconds when > 1e6, else seconds from now).
func retryAfter(h http.Header, now time.Time) (time.Duration, bool) {
	if ra := h.Get("Retry-After"); ra != "" {
		if s, err := strconv.ParseFloat(ra, 64); err == nil {
			return time.Duration(math.Max(0, s*1000)) * time.Millisecond, true
		}
		if t, err := http.ParseTime(ra); err == nil {
			return max(0, t.Sub(now)), true
		}
	}
	if reset := h.Get("x-ratelimit-reset"); reset != "" {
		epoch, err := strconv.ParseFloat(reset, 64)
		if err != nil {
			return 0, false
		}
		var ms float64
		if epoch > 1e6 {
			ms = epoch*1000 - float64(now.UnixMilli())
		} else {
			ms = epoch * 1000
		}
		if ms > 0 {
			return time.Duration(ms) * time.Millisecond, true
		}
	}
	return 0, false
}

func toAPIError(res *http.Response, raw []byte) *APIError {
	wait, has := retryAfter(res.Header, time.Now())
	var env struct {
		RequestID string `json:"request_id"`
		Error     *struct {
			Code    *string         `json:"code"`
			Message string          `json:"message"`
			Details json.RawMessage `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &env) == nil && env.Error != nil && env.Error.Code != nil {
		details := env.Error.Details
		if string(details) == "null" {
			details = nil
		}
		return &APIError{
			Status: res.StatusCode, Code: *env.Error.Code, Message: env.Error.Message,
			RequestID: env.RequestID, Details: details, RetryAfter: wait, HasRetryAfter: has,
		}
	}
	msg := string(raw)
	if len(msg) > 300 {
		msg = msg[:300]
	}
	if msg == "" {
		msg = http.StatusText(res.StatusCode)
	}
	if msg == "" {
		msg = "HTTP " + strconv.Itoa(res.StatusCode)
	}
	return &APIError{
		Status: res.StatusCode, Code: "HTTP_" + strconv.Itoa(res.StatusCode), Message: msg,
		RetryAfter: wait, HasRetryAfter: has,
	}
}

// pathParam escapes one path segment, as the other SDKs do.
func pathParam(v string) string { return url.PathEscape(v) }

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
