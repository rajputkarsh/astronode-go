// Command gen writes operations_gen.go: one named method per OpenAPI
// operation, grouped by the operation's first tag. Names follow the same rule
// as the TypeScript and Python SDKs (sdks/python/api-client/gen_operations.py),
// Pascal-cased:
//
//	POST /v1/charts/birth             -> client.Charts.Birth(ctx, body)
//	POST /v1/dosha/sade-sati          -> client.Doshas.SadeSati(ctx, body)
//	GET  /v1/reports/{id}             -> client.Reports.Get(ctx, id)
//	GET  /v1/horoscope/daily/{sign}   -> client.Horoscope.Daily(ctx, sign)
//
// Run from sdks/go:  go run ./internal/gen        (or: go generate ./...)
// CI / drift check:  go run ./internal/gen -check
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"os"
	"regexp"
	"sort"
	"strings"
)

// skipped operations, with the reason; every other operation must map.
var skipped = map[string]string{
	"GET /v1/openapi.json":     "the spec itself, not an envelope; the TypeScript and Python SDKs skip it too - use client.Do",
	"GET /v1/reports/{id}/pdf": "application/pdf, not an envelope - download it from the job's pdf_url (client.Do returns the raw Body)",
}

var verbs = []string{"get", "post", "put", "patch", "delete"}

var verbWord = map[string]string{
	"get": "get", "post": "compute", "put": "update", "patch": "patch", "delete": "remove",
}

type param struct {
	Name     string `json:"name"`
	In       string `json:"in"`
	Required bool   `json:"required"`
}

type operation struct {
	Tags        []string        `json:"tags"`
	Summary     string          `json:"summary"`
	Parameters  []param         `json:"parameters"`
	RequestBody json.RawMessage `json:"requestBody"`
}

type method struct {
	Name, Verb, Path, Summary string
	PathParams                []string
	Query                     []string
	HasBody                   bool
}

var (
	nonAlnum  = regexp.MustCompile(`[^A-Za-z0-9]+`)
	pathParam = regexp.MustCompile(`^\{(.*)\}$`)
	trailingS = regexp.MustCompile(`s$`)
	goIdent   = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
)

func snake(s string) string {
	var parts []string
	for _, p := range nonAlnum.Split(s, -1) {
		if p != "" {
			parts = append(parts, strings.ToLower(p))
		}
	}
	return strings.Join(parts, "_")
}

func norm(s string) string {
	return trailingS.ReplaceAllString(regexp.MustCompile(`[^a-z0-9]`).ReplaceAllString(strings.ToLower(s), ""), "")
}

// methodName is gen_operations.py's method_name, unchanged.
func methodName(verb, path, tag string) string {
	var segs []string
	for _, s := range strings.Split(path, "/") {
		if s != "" {
			segs = append(segs, s)
		}
	}
	if len(segs) > 0 && segs[0] == "v1" {
		segs = segs[1:]
	}
	var nameSegs []string
	for _, s := range segs {
		if !pathParam.MatchString(s) {
			nameSegs = append(nameSegs, s)
		}
	}
	if len(nameSegs) > 1 && norm(nameSegs[0]) == norm(tag) {
		nameSegs = nameSegs[1:]
	}
	name := snake(strings.Join(nameSegs, " "))
	if name == "" || norm(name) == norm(tag) {
		name = verbWord[verb]
	}
	return name
}

func pascal(snakeName string) string {
	var b strings.Builder
	for _, p := range strings.Split(snakeName, "_") {
		if p != "" {
			b.WriteString(strings.ToUpper(p[:1]) + p[1:])
		}
	}
	return b.String()
}

// groupName keeps the tag's own casing (KP, LalKitab), minus non-alphanumerics.
func groupName(tag string) string {
	s := nonAlnum.ReplaceAllString(tag, "")
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func argName(p string) string {
	s := snake(p)
	parts := strings.Split(s, "_")
	for i := 1; i < len(parts); i++ {
		if parts[i] != "" {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	out := strings.Join(parts, "")
	switch out {
	case "", "ctx", "body", "opts", "type", "func", "map", "range", "go", "var":
		out += "Param"
	}
	return out
}

func main() {
	specPath := flag.String("spec", "openapi.json", "OpenAPI document")
	outPath := flag.String("out", "operations_gen.go", "output file")
	check := flag.Bool("check", false, "fail if the output file is stale instead of writing it")
	flag.Parse()

	src, err := generate(*specPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
	if *check {
		cur, err := os.ReadFile(*outPath)
		if err != nil || !bytes.Equal(cur, src) {
			fmt.Fprintf(os.Stderr, "gen: %s is stale - run `go run ./internal/gen`\n", *outPath)
			os.Exit(1)
		}
		fmt.Println("gen: up to date")
		return
	}
	if err := os.WriteFile(*outPath, src, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func generate(specPath string) ([]byte, error) {
	raw, err := os.ReadFile(specPath)
	if err != nil {
		return nil, err
	}
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		return nil, err
	}

	groups := map[string]map[string]method{}
	total, skippedSeen := 0, 0
	paths := make([]string, 0, len(spec.Paths))
	for p := range spec.Paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, path := range paths {
		item := spec.Paths[path]
		for _, verb := range verbs {
			rawOp, ok := item[verb]
			if !ok {
				continue
			}
			key := strings.ToUpper(verb) + " " + path
			if _, skip := skipped[key]; skip {
				skippedSeen++
				continue
			}
			var op operation
			if err := json.Unmarshal(rawOp, &op); err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			tag := "Default"
			if len(op.Tags) > 0 {
				tag = op.Tags[0]
			}
			group := groupName(tag)
			if !goIdent.MatchString(group) {
				return nil, fmt.Errorf("%s: tag %q does not make a Go identifier", key, tag)
			}
			bucket := groups[group]
			if bucket == nil {
				bucket = map[string]method{}
				groups[group] = bucket
			}
			name := methodName(verb, path, tag)
			if _, dup := bucket[name]; dup {
				alt := name + "_" + verb
				if _, dup2 := bucket[alt]; dup2 {
					alt = name + "_" + snake(path)
				}
				name = alt
			}
			if _, dup := bucket[name]; dup {
				return nil, fmt.Errorf("%s: method name %q collides in group %s", key, name, group)
			}
			m := method{
				Name: pascal(name), Verb: strings.ToUpper(verb), Path: path,
				Summary: strings.Join(strings.Fields(op.Summary), " "),
			}
			if !goIdent.MatchString(m.Name) {
				return nil, fmt.Errorf("%s: method name %q is not a Go identifier", key, m.Name)
			}
			declared := map[string]bool{}
			for _, prm := range op.Parameters {
				switch prm.In {
				case "path":
					declared[prm.Name] = true
				case "query":
					q := prm.Name
					if prm.Required {
						q += " (required)"
					}
					m.Query = append(m.Query, q)
				}
			}
			for _, seg := range strings.Split(path, "/") {
				if sm := pathParam.FindStringSubmatch(seg); sm != nil {
					if !declared[sm[1]] {
						return nil, fmt.Errorf("%s: path parameter {%s} is not declared", key, sm[1])
					}
					m.PathParams = append(m.PathParams, sm[1])
				}
			}
			if len(m.PathParams) != len(declared) {
				return nil, fmt.Errorf("%s: declared path parameters not all in the path", key)
			}
			if len(op.RequestBody) > 0 {
				var rb struct {
					Content map[string]json.RawMessage `json:"content"`
				}
				if err := json.Unmarshal(op.RequestBody, &rb); err != nil {
					return nil, fmt.Errorf("%s: %w", key, err)
				}
				if _, ok := rb.Content["application/json"]; !ok {
					return nil, fmt.Errorf("%s: request body is not application/json", key)
				}
				m.HasBody = true
			}
			bucket[name] = m
			total++
		}
	}
	if skippedSeen != len(skipped) {
		return nil, fmt.Errorf("a skipped operation is no longer in the spec - update the skip list")
	}

	groupNames := make([]string, 0, len(groups))
	for g := range groups {
		groupNames = append(groupNames, g)
	}
	sort.Strings(groupNames)

	var b bytes.Buffer
	fmt.Fprintf(&b, "// Code generated by internal/gen from openapi.json; DO NOT EDIT.\n")
	fmt.Fprintf(&b, "// %d operations in %d groups.\n\npackage astronode\n\nimport \"context\"\n\n", total, len(groupNames))
	b.WriteString("// services holds one field per API area; it is embedded in Client.\ntype services struct {\n")
	for _, g := range groupNames {
		fmt.Fprintf(&b, "\t%s *%sService\n", g, g)
	}
	b.WriteString("}\n\nfunc (c *Client) wire() {\n\tc.services = services{\n")
	for _, g := range groupNames {
		fmt.Fprintf(&b, "\t\t%s: &%sService{c: c},\n", g, g)
	}
	b.WriteString("\t}\n}\n")

	for _, g := range groupNames {
		fmt.Fprintf(&b, "\n// %sService groups the %s endpoints.\ntype %sService struct{ c *Client }\n", g, g, g)
		names := make([]string, 0, len(groups[g]))
		for n := range groups[g] {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			m := groups[g][n]
			doc := m.Summary
			if doc == "" {
				doc = "calls the endpoint"
			}
			fmt.Fprintf(&b, "\n// %s: %s\n//\n// %s %s", m.Name, doc, m.Verb, m.Path)
			if len(m.Query) > 0 {
				fmt.Fprintf(&b, "\n//\n// Query parameters (astronode.WithQuery): %s.", strings.Join(m.Query, ", "))
			}
			args := []string{"ctx context.Context"}
			for _, p := range m.PathParams {
				args = append(args, argName(p)+" string")
			}
			bodyExpr := "nil"
			if m.HasBody {
				args = append(args, "body any")
				bodyExpr = "body"
			}
			args = append(args, "opts ...RequestOption")
			pathExpr := fmt.Sprintf("%q", m.Path)
			if len(m.PathParams) > 0 {
				pathExpr = `""`
				rest := m.Path
				var parts []string
				for _, p := range m.PathParams {
					i := strings.Index(rest, "{"+p+"}")
					parts = append(parts, fmt.Sprintf("%q", rest[:i]), "pathParam("+argName(p)+")")
					rest = rest[i+len(p)+2:]
				}
				if rest != "" {
					parts = append(parts, fmt.Sprintf("%q", rest))
				}
				pathExpr = strings.Join(parts, " + ")
			}
			fmt.Fprintf(&b, "\nfunc (s *%sService) %s(%s) (*Response, error) {\n\treturn s.c.Do(ctx, %q, %s, %s, opts...)\n}\n",
				g, m.Name, strings.Join(args, ", "), m.Verb, pathExpr, bodyExpr)
		}
	}
	return format.Source(b.Bytes())
}
