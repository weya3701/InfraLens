package main

import (
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestOpenAPIMatchesRoutes keeps docs/openapi.yaml in step with the routes
// the server registers: every "METHOD /path" pattern in the API sources must
// be documented, and the document must not describe routes that do not exist.
func TestOpenAPIMatchesRoutes(t *testing.T) {
	raw, err := os.ReadFile("docs/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Info  struct{ Version string }
		Paths map[string]map[string]any
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.Info.Version != version {
		t.Errorf("docs/openapi.yaml 版本 %s 與程式 %s 不符", spec.Info.Version, version)
	}
	documented := []string{}
	for path, ops := range spec.Paths {
		for method := range ops {
			if method != "parameters" {
				documented = append(documented, strings.ToUpper(method)+" "+path)
			}
		}
	}

	// Routes served by the handler in main.go rather than a ServeMux pattern.
	registered := []string{"GET /schema", "POST /open", "POST /analyze", "GET /sample", "GET /template"}
	pattern := regexp.MustCompile(`HandleFunc\("(GET|POST|PUT|PATCH|DELETE) (/api/[^"]*)"`)
	for _, f := range []string{"api.go", "integration.go"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range pattern.FindAllStringSubmatch(string(src), -1) {
			registered = append(registered, m[1]+" "+m[2])
		}
	}
	sort.Strings(documented)
	sort.Strings(registered)
	for _, r := range registered {
		if !slices.Contains(documented, r) {
			t.Errorf("docs/openapi.yaml 缺少 %s", r)
		}
	}
	for _, d := range documented {
		if !slices.Contains(registered, d) {
			t.Errorf("docs/openapi.yaml 描述了不存在的路由 %s", d)
		}
	}
}
