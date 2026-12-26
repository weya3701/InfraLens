package main

import (
	"net/http"
	"net/http/httptest"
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
	registered := []string{"GET /schema", "POST /open", "POST /analyze", "GET /sample", "GET /template", "GET /api/docs", "GET /api/openapi.yaml"}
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

// TestAPIDocs serves Swagger UI and the spec from the binary in offline mode,
// without sign-in and without referencing any outside host.
func TestAPIDocs(t *testing.T) {
	host := "127.0.0.1:1234"
	h := handler(localSite(host), nil)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://"+host+path, nil))
		return w
	}
	for path, want := range map[string]string{
		"/api/docs":                      "text/html",
		"/api/docs/init.js":              "text/javascript",
		"/api/docs/swagger-ui-bundle.js": "text/javascript",
		"/api/docs/swagger-ui.css":       "text/css",
		"/api/openapi.yaml":              "application/yaml",
	} {
		w := get(path)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), want) || w.Body.Len() == 0 {
			t.Fatalf("%s：%d %s", path, w.Code, w.Header().Get("Content-Type"))
		}
	}
	page := get("/api/docs").Body.String() + get("/api/docs/init.js").Body.String()
	if strings.Contains(page, "https://") || strings.Contains(page, "http://") || !strings.Contains(page, "validatorUrl: null") {
		t.Fatal("文件頁不可引用外部網址，且須關閉線上驗證")
	}
	if !strings.Contains(get("/api/openapi.yaml").Body.String(), "openapi: 3.1.0") {
		t.Fatal("規格內容錯誤")
	}
	if w := get("/api/docs/other"); w.Code != 503 {
		t.Fatalf("其他路徑仍依離線模式回傳 503：%d", w.Code)
	}
}
