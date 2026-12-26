package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/weya3701/InfraLens/internal/store"
)

func TestHTTP(t *testing.T) {
	host := "127.0.0.1:1234"
	h := handler(localSite(host), nil)
	body, _ := files.ReadFile("examples/ACME-M01.yaml")
	post := func(endpoint, origin, header, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://"+host+endpoint, strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("X-InfraLens", header)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if post("/open", "https://external.invalid", "1", string(body)).Code != 403 || post("/analyze", "", "", "{}").Code == 200 {
		t.Fatal("foreign request accepted")
	}
	var first, second map[string]any
	if e := json.Unmarshal(post("/open", "", "1", string(body)).Body.Bytes(), &first); e != nil || first["doc"] == nil {
		t.Fatal(e)
	}
	data, _ := json.Marshal(first["doc"])
	if e := json.Unmarshal(post("/analyze", "", "1", string(data)).Body.Bytes(), &second); e != nil || !reflect.DeepEqual(first, second) {
		t.Fatal("JSON round-trip", e)
	}
	w := post("/open", "", "1", strings.Replace(string(body), "registry.example.com", "admin:SECRET@registry.example.com", 1))
	if strings.Contains(w.Body.String(), "SECRET") || !strings.Contains(w.Body.String(), "V11") {
		t.Fatal("unsafe error")
	}
}

func TestAPIOffline(t *testing.T) {
	host := "127.0.0.1:1234"
	h := handler(localSite(host), nil)
	for path, want := range map[string]int{"/api/status": 200, "/api/machines": 503, "/template": 200, "/sample": 200} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://"+host+path, nil))
		if w.Code != want {
			t.Fatalf("%s：%d", path, w.Code)
		}
	}
}

func TestAPIWithDatabase(t *testing.T) {
	url := os.Getenv("INFRALENS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("未設定 INFRALENS_TEST_DATABASE_URL（請用 infra/scripts/db.sh gotest）")
	}
	api, st, err := openDatabase(url, latestMigration())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	username := fmt.Sprintf("api-%d", time.Now().UnixNano())
	if _, err := st.CreateUser(context.Background(), nil, store.NewUser{Username: username, DisplayName: "API", Password: "api password 123", Admin: true}); err != nil {
		t.Fatal(err)
	}
	host := "127.0.0.1:1234"
	h := handler(localSite(host), api)
	var cookie *http.Cookie
	call := func(method, path, header string, body any) (int, map[string]any) {
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, "http://"+host+path, r)
		req.Header.Set("X-InfraLens", header)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		for _, c := range w.Result().Cookies() {
			if c.Name == sessionCookie {
				cookie = c
			}
		}
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, out := call("GET", "/api/status", "", nil); code != 200 || out["database"] != true {
		t.Fatal("status", code, out)
	}
	if code, _ := call("GET", "/api/machines", "", nil); code != 401 {
		t.Fatal("未登入應回傳 401", code)
	}
	if code, _ := call("POST", "/api/login", "", map[string]string{"username": username, "password": "api password 123"}); code != 403 {
		t.Fatal("登入也須帶 X-InfraLens", code)
	}
	for range 5 {
		if code, out := call("POST", "/api/login", "1", map[string]string{"username": "nobody", "password": "wrong password"}); code != 400 || out["error"] != "帳號或密碼錯誤" {
			t.Fatal("錯誤帳密", code, out)
		}
	}
	if code, _ := call("POST", "/api/login", "1", map[string]string{"username": "nobody", "password": "wrong password"}); code != 429 {
		t.Fatal("連續失敗應暫時鎖定", code)
	}
	if code, out := call("POST", "/api/login", "1", map[string]string{"username": username, "password": "api password 123"}); code != 200 || cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("登入", code, out, cookie)
	}
	if code, out := call("GET", "/api/me", "", nil); code != 200 || out["user"].(map[string]any)["username"] != username {
		t.Fatal("me", code, out)
	}
	customer := fmt.Sprintf("API-%d", time.Now().UnixNano())
	if code, _ := call("POST", "/api/machines", "", map[string]string{"customer": customer, "code": "M01"}); code != 403 {
		t.Fatal("缺少 X-InfraLens 應拒絕", code)
	}
	if code, _ := call("POST", "/api/machines", "1", map[string]string{"customer": customer, "code": "bad code"}); code != 400 {
		t.Fatal("無效代號", code)
	}
	code, m := call("POST", "/api/machines", "1", map[string]string{"customer": customer, "code": "M01"})
	if code != 201 {
		t.Fatal("建立機台", code, m)
	}
	if code, _ := call("POST", "/api/machines", "1", map[string]string{"customer": customer, "code": "M01"}); code != 409 {
		t.Fatal("重複機台", code)
	}
	sample, _ := files.ReadFile("examples/ACME-M01.yaml")
	req := httptest.NewRequest(http.MethodPost, "http://"+host+"/open", bytes.NewReader(sample))
	req.Header.Set("X-InfraLens", "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var first map[string]any
	json.Unmarshal(w.Body.Bytes(), &first)
	doc := first["doc"]

	code, d := call("POST", "/api/machines/"+m["id"].(string)+"/drafts", "1", map[string]any{"title": "首次建置", "doc": doc})
	if code != 201 || d["saveNo"] != float64(1) {
		t.Fatal("建立草稿", code, d)
	}
	draftPath := "/api/drafts/" + d["id"].(string)
	if code, out := call("PUT", draftPath, "1", map[string]any{"saveNo": 1, "doc": doc}); code != 200 || out["saveNo"] != float64(2) {
		t.Fatal("儲存", code, out)
	}
	if code, out := call("PUT", draftPath, "1", map[string]any{"saveNo": 1, "doc": doc}); code != 409 || out["current"] == nil {
		t.Fatal("舊序號應衝突", code, out)
	}
	if code, out := call("PUT", draftPath, "1", map[string]any{"saveNo": 2, "doc": map[string]any{"schemaVersion": "4.2"}}); code != 422 || out["report"] == nil {
		t.Fatal("無效文件應回傳 422", code, out)
	}
	if code, out := call("GET", "/api/machines/"+m["id"].(string), "", nil); code != 200 || len(out["drafts"].([]any)) != 1 {
		t.Fatal("機台", code, out)
	}
	if code, _ := call("GET", "/api/drafts/not-a-uuid", "", nil); code != 404 {
		t.Fatal("無效 ID", code)
	}
	if code, out := call("GET", "/api/users", "", nil); code != 200 || len(out["users"].([]any)) == 0 {
		t.Fatal("管理員列出帳號", code)
	}

	// --- 發佈凍版與 /api/v1 ---
	code, rel := call("POST", draftPath+"/release", "1", map[string]any{"saveNo": 2, "releaseRef": "REL-1"})
	if code != 201 || rel["revision"] == nil {
		t.Fatal("發佈", code, rel)
	}
	revID := rel["revision"].(map[string]any)["id"].(string)
	code, tok := call("POST", "/api/tokens", "1", map[string]any{"name": "pipeline"})
	if code != 201 || tok["secret"] == nil {
		t.Fatal("建立權杖", code, tok)
	}
	secret := tok["secret"].(string)
	v1 := func(path, bearer, etag string) (int, http.Header, []byte) {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Header(), w.Body.Bytes()
	}
	if code, hdr, _ := v1("/api/v1/machines", "", ""); code != 401 || hdr.Get("WWW-Authenticate") == "" {
		t.Fatal("未帶權杖應回傳 401", code)
	}
	if code, _, _ := v1("/api/v1/machines", "ilk_wrong", ""); code != 401 {
		t.Fatal("錯誤權杖應回傳 401", code)
	}
	cookieOnly := httptest.NewRequest(http.MethodGet, "http://"+host+"/api/v1/machines", nil)
	cookieOnly.AddCookie(cookie)
	if w := httptest.NewRecorder(); func() int { h.ServeHTTP(w, cookieOnly); return w.Code }() != 401 {
		t.Fatal("/api/v1 不接受工作階段 Cookie")
	}
	code, _, body := v1("/api/v1/machines/by-code/"+neturl.PathEscape(customer)+"/M01", secret, "")
	if code != 200 || !strings.Contains(string(body), m["id"].(string)) {
		t.Fatal("以客戶與代號查詢", code, string(body))
	}
	code, _, body = v1("/api/v1/machines/"+m["id"].(string)+"/revisions?kind=release", secret, "")
	if code != 200 || !strings.Contains(string(body), revID) || !strings.Contains(string(body), `"ref":"REL-1"`) {
		t.Fatal("發佈版本清單", code, string(body))
	}
	code, hdr, body := v1("/api/v1/revisions/"+revID+"/plan", secret, "")
	var plan struct {
		Revision struct{ Kind, SHA256 string }
		Stages   [][]string
		Software []struct{ ID string }
	}
	if json.Unmarshal(body, &plan); code != 200 || plan.Revision.Kind != "release" || len(plan.Revision.SHA256) != 64 || len(plan.Stages) != 3 || len(plan.Software) != 4 {
		t.Fatal("部署計畫", code, string(body))
	}
	if code, _, _ := v1("/api/v1/revisions/"+revID+"/plan", secret, hdr.Get("ETag")); code != 304 {
		t.Fatal("ETag 相同應回傳 304", code)
	}
	if code, _, body := v1("/api/v1/revisions/"+revID+"/plan?strict=true", secret, ""); code != 422 || !strings.Contains(string(body), "S02") {
		t.Fatal("嚴格模式應拒絕未鎖定 digest", code, string(body))
	}
	if code, _, _ := v1("/api/v1/revisions/"+revID+"/plan?device=nope", secret, ""); code != 404 {
		t.Fatal("不存在的設備", code)
	}
	if code, hdr, body := v1("/api/v1/revisions/"+revID+"/hosts?format=ansible", secret, ""); code != 200 || !strings.Contains(hdr.Get("Content-Type"), "yaml") || !strings.Contains(string(body), "ansible_host: 10.20.0.11") {
		t.Fatal("Ansible inventory", code, string(body))
	}
	if code, _, body := v1("/api/v1/revisions/"+revID+"?format=yaml", secret, ""); code != 200 || !strings.Contains(string(body), "schemaVersion:") {
		t.Fatal("YAML 版本", code, string(body))
	}
	tokenID := tok["token"].(map[string]any)["id"].(string)
	if code, _ := call("DELETE", "/api/tokens/"+tokenID, "1", nil); code != 200 {
		t.Fatal("撤銷權杖", code)
	}
	if code, _, _ := v1("/api/v1/machines", secret, ""); code != 401 {
		t.Fatal("撤銷後應回傳 401", code)
	}

	if code, _ := call("POST", "/api/logout", "1", nil); code != 200 {
		t.Fatal("登出", code)
	}
	if code, _ := call("GET", "/api/machines", "", nil); code != 401 {
		t.Fatal("登出後應回傳 401", code)
	}
}
