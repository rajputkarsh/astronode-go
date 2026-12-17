package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommittedOutputIsCurrent(t *testing.T) {
	got, err := generate("../../openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	cur, err := os.ReadFile("../../operations_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, cur) {
		t.Fatal("operations_gen.go is stale - run `go run ./internal/gen`")
	}
}

func TestNamingMatchesTheOtherSDKs(t *testing.T) {
	cases := []struct{ verb, path, tag, want string }{
		{"post", "/v1/charts/birth", "Charts", "birth"},
		{"post", "/v1/dosha/sade-sati", "Doshas", "sade_sati"},
		{"get", "/v1/reports/{id}", "Reports", "get"},
		{"get", "/v1/horoscope/daily/{sign}", "Horoscope", "daily"},
		{"post", "/v1/kundli", "Charts", "kundli"},
		{"post", "/v1/yogas", "Engine", "yogas"},
		{"post", "/v1/vastu", "Vastu", "compute"},
	}
	for _, c := range cases {
		if got := methodName(c.verb, c.path, c.tag); got != c.want {
			t.Errorf("%s %s = %q, want %q", c.verb, c.path, got, c.want)
		}
	}
	if pascal("sade_sati") != "SadeSati" || groupName("LalKitab") != "LalKitab" || argName("birth_input") != "birthInput" {
		t.Error("casing")
	}
}

func writeSpec(t *testing.T, paths string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "spec.json")
	// Every skipped operation must exist in a spec, so the helper includes them.
	body := `{"paths":{"/v1/openapi.json":{"get":{"tags":["Default"]}},"/v1/reports/{id}/pdf":{"get":{"tags":["Reports"]}},` + paths + `}}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFailsLoudly(t *testing.T) {
	bad := map[string]string{
		"undeclared path param": `"/v1/x/{id}":{"get":{"tags":["X"]}}`,
		"non-JSON body":         `"/v1/x":{"post":{"tags":["X"],"requestBody":{"content":{"text/plain":{}}}}}`,
		"bad tag":               `"/v1/x":{"post":{"tags":["9 lives"]}}`,
	}
	for name, paths := range bad {
		if _, err := generate(writeSpec(t, paths)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	// The skip list must still match the spec.
	p := filepath.Join(t.TempDir(), "spec.json")
	_ = os.WriteFile(p, []byte(`{"paths":{"/v1/x":{"post":{"tags":["X"]}}}}`), 0o644)
	if _, err := generate(p); err == nil || !strings.Contains(err.Error(), "skip") {
		t.Errorf("stale skip list: %v", err)
	}
}

func TestCollisionsGetTheVerbSuffix(t *testing.T) {
	src, err := generate(writeSpec(t, `"/v1/x/thing":{"get":{"tags":["X"]},"post":{"tags":["X"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(src, []byte(") Thing(")) || !bytes.Contains(src, []byte(") ThingPost(")) {
		t.Errorf("collision naming:\n%s", src)
	}
}
