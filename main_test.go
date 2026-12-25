package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestHTTP(t *testing.T) {
	host := "127.0.0.1:1234"
	h := handler(host)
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
