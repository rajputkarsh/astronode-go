package astronode

// Live test against a running API. Skipped unless both are set:
//
//	ASTRONODE_BASE_URL      e.g. http://127.0.0.1:4021
//	ASTRONODE_API_KEY_FILE  a file holding the key (never put the key itself in env or logs)
//
// It needs a key on a plan that includes Starter endpoints (POST /v1/kundli).

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func liveClient(t *testing.T) *Client {
	t.Helper()
	base, keyFile := os.Getenv("ASTRONODE_BASE_URL"), os.Getenv("ASTRONODE_API_KEY_FILE")
	if base == "" || keyFile == "" {
		t.Skip("set ASTRONODE_BASE_URL and ASTRONODE_API_KEY_FILE to run the live test")
	}
	key, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(Config{APIKey: strings.TrimSpace(string(key)), BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var liveBirth = map[string]any{"date": "1990-06-15", "time": "14:30", "tz_offset_minutes": 330, "lat": 28.6139, "lng": 77.209}

func with(extra map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range liveBirth {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func TestLive(t *testing.T) {
	c := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	type call struct {
		name string
		run  func() (*Response, error)
	}
	partner := map[string]any{"date": "1992-03-14", "time": "08:15", "tz_offset_minutes": 330, "lat": 19.076, "lng": 72.8777}
	calls := []call{
		// Every GET operation.
		{"Meta.Usage", func() (*Response, error) { return c.Meta.Usage(ctx) }},
		{"Meta.Ayanamsa", func() (*Response, error) { return c.Meta.Ayanamsa(ctx) }},
		{"Meta.Ayanamsa?at", func() (*Response, error) {
			return c.Meta.Ayanamsa(ctx, WithQuery("at", "2026-12-17T06:00:00+05:30"))
		}},
		{"Horoscope.Daily", func() (*Response, error) {
			return c.Horoscope.Daily(ctx, "Aries", WithQuery("date", "2026-12-17"))
		}},
		{"Horoscope.Love", func() (*Response, error) { return c.Horoscope.Love(ctx, "Leo") }},
		{"Western.SunSignDaily", func() (*Response, error) { return c.Western.SunSignDaily(ctx, "Aries") }},
		{"Western.SunSignWeekly", func() (*Response, error) { return c.Western.SunSignWeekly(ctx, "Taurus") }},
		{"Western.SunSignMonthly", func() (*Response, error) { return c.Western.SunSignMonthly(ctx, "Pisces") }},
		{"Western.ChineseZodiac", func() (*Response, error) { return c.Western.ChineseZodiac(ctx, "1990") }},
		{"Western.ChineseForecast", func() (*Response, error) { return c.Western.ChineseForecast(ctx, "Horse", "2026") }},
		// A spread of POSTs, including the P2 endpoints.
		{"Charts.Birth", func() (*Response, error) { return c.Charts.Birth(ctx, liveBirth) }},
		{"Charts.Birth+ayanamsa", func() (*Response, error) { return c.Charts.Birth(ctx, with(map[string]any{"ayanamsa": "raman"})) }},
		{"Charts.Kundli", func() (*Response, error) {
			return c.Charts.Kundli(ctx, with(map[string]any{"as_of": "2026-12-17T00:00:00Z", "sections": []string{"chart", "dasha"}}))
		}},
		{"Charts.Image", func() (*Response, error) {
			return c.Charts.Image(ctx, with(map[string]any{"style": "south", "division": 9}))
		}},
		{"Charts.Batch", func() (*Response, error) {
			return c.Charts.Batch(ctx, map[string]any{"births": []any{with(map[string]any{"id": "a"}), with(map[string]any{"id": "b"})}},
				WithIdempotencyKey("go-sdk-live-"+time.Now().Format("150405.000")))
		}},
		{"Engine.Yogas", func() (*Response, error) { return c.Engine.Yogas(ctx, liveBirth) }},
		{"Dasha.Vimshottari", func() (*Response, error) { return c.Dasha.Vimshottari(ctx, liveBirth) }},
		{"Doshas.SadeSati", func() (*Response, error) { return c.Doshas.SadeSati(ctx, liveBirth) }},
		{"Western.NatalChart", func() (*Response, error) { return c.Western.NatalChart(ctx, liveBirth) }},
		{"Numerology.Pythagorean", func() (*Response, error) {
			return c.Numerology.Pythagorean(ctx, map[string]any{"name": "Asha Rao", "dob": "1990-06-15", "number": "life-path"})
		}},
		{"Compatibility.Batch", func() (*Response, error) {
			return c.Compatibility.Batch(ctx, map[string]any{"pairs": []any{map[string]any{"id": "p1", "person_a": liveBirth, "person_b": partner}}})
		}},
	}
	for _, cl := range calls {
		res, err := cl.run()
		if err != nil {
			t.Errorf("%s: %v", cl.name, err)
			continue
		}
		if res.StatusCode/100 != 2 || res.RequestID == "" || len(res.Data) == 0 {
			t.Errorf("%s: status %d, request_id %q, %d bytes of data", cl.name, res.StatusCode, res.RequestID, len(res.Data))
		}
	}

	// GET /v1/health answers {"status": ...} without the envelope; Body has it.
	health, err := c.Meta.Health(ctx)
	if err != nil || health.StatusCode != 200 || !strings.Contains(string(health.Body), `"status"`) {
		t.Errorf("Meta.Health: %v %s", err, health.Body)
	}

	// Decoding into the caller's own types.
	res, err := c.Charts.Image(ctx, with(map[string]any{"style": "north"}))
	if err != nil {
		t.Fatal(err)
	}
	var img struct {
		SVG         string `json:"svg"`
		ContentType string `json:"content_type"`
	}
	if err := res.Decode(&img); err != nil || !strings.HasPrefix(img.SVG, "<svg") || img.ContentType != "image/svg+xml" {
		t.Errorf("chart image decode: %v %q %.40q", err, img.ContentType, img.SVG)
	}
	res, err = c.Charts.Batch(ctx, map[string]any{"births": []any{with(map[string]any{"id": "x"})}})
	if err != nil {
		t.Fatal(err)
	}
	var batch struct {
		Count   int `json:"count"`
		Results []struct {
			ID   string          `json:"id"`
			Data json.RawMessage `json:"data"`
		} `json:"results"`
	}
	if err := res.Decode(&batch); err != nil || batch.Count != 1 || batch.Results[0].ID != "x" {
		t.Errorf("batch decode: %v %+v", err, batch)
	}

	// The async report flow: create, then GET /v1/reports/{id}.
	rep, err := c.Reports.Compatibility(ctx, map[string]any{"person_a": liveBirth, "person_b": partner})
	if err != nil {
		t.Fatalf("Reports.Compatibility: %v", err)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := rep.Decode(&created); err != nil || created.ID == "" {
		t.Fatalf("report id: %v %s", err, rep.Data)
	}
	got, err := c.Reports.Get(ctx, created.ID)
	if err != nil || got.StatusCode != 200 {
		t.Errorf("Reports.Get: %v", err)
	}

	// The escape hatch, including a non-envelope endpoint.
	spec, err := c.Do(ctx, "GET", "/v1/openapi.json", nil)
	if err != nil || !strings.Contains(string(spec.Body), `"openapi"`) {
		t.Errorf("Do openapi.json: %v", err)
	}

	// Errors come back typed.
	_, err = c.Charts.Birth(ctx, map[string]any{"date": "not-a-date"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !apiErr.IsValidationError() || apiErr.RequestID == "" {
		t.Errorf("validation error: %v", err)
	}
	_, err = c.Horoscope.Daily(ctx, "aries")
	if !errors.As(err, &apiErr) || apiErr.Code != "VALIDATION_ERROR" {
		t.Errorf("bad sign: %v", err)
	}
	bad, _ := NewClient(Config{APIKey: "aie_live_not_a_key", BaseURL: os.Getenv("ASTRONODE_BASE_URL")})
	_, err = bad.Charts.Birth(ctx, liveBirth)
	if !errors.As(err, &apiErr) || !apiErr.IsAuthError() {
		t.Errorf("bad key: %v", err)
	}
}
