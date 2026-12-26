package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/weya3701/InfraLens/internal/model"
	"github.com/weya3701/InfraLens/internal/store"
)

// Integration API: release freezes and API tokens are managed through the
// session API; pipelines read frozen revisions under /api/v1 with a bearer
// token. Every /api/v1 endpoint is a read, so no X-InfraLens header is needed.

func (a *dbAPI) integrationRoutes(mux *http.ServeMux) {
	// --- 發佈凍版（核准者）---
	mux.HandleFunc("POST /api/drafts/{id}/release", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
		var req struct {
			SaveNo     int
			ReleaseRef string
			DryRun     bool
		}
		if !readJSON(w, r, &req) {
			return
		}
		if req.SaveNo < 1 {
			apiError(w, 400, "須提供 saveNo")
			return
		}
		res, err := a.store.Release(r.Context(), actor, id, req.SaveNo, req.ReleaseRef, req.DryRun)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, map[bool]int{true: 200, false: 201}[req.DryRun], res)
	}))

	// --- API 權杖（管理員）---
	mux.HandleFunc("GET /api/tokens", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		list, err := a.store.ListTokens(r.Context(), actor)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"tokens": list})
	}))
	mux.HandleFunc("POST /api/tokens", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		var req struct {
			Name       string
			CustomerID *string
			ExpiresAt  *string
		}
		if !readJSON(w, r, &req) {
			return
		}
		in := store.NewToken{Name: req.Name}
		if req.CustomerID != nil && *req.CustomerID != "" {
			if !uuidPattern.MatchString(*req.CustomerID) {
				apiError(w, 404, store.ErrNotFound.Error())
				return
			}
			in.CustomerID = req.CustomerID
		}
		if req.ExpiresAt != nil && *req.ExpiresAt != "" {
			t, err := time.Parse(time.RFC3339, *req.ExpiresAt)
			if err != nil {
				apiError(w, 400, "到期時間須為含時區的 RFC 3339 格式")
				return
			}
			in.ExpiresAt = &t
		}
		t, secret, err := a.store.CreateToken(r.Context(), actor, in)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 201, map[string]any{"token": t, "secret": secret})
	}))
	mux.HandleFunc("DELETE /api/tokens/{id}", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
		if err := a.store.RevokeToken(r.Context(), actor, id); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{})
	}))

	// --- /api/v1：pipeline 與外部服務（Bearer 權杖，唯讀）---
	mux.HandleFunc("GET /api/v1/machines", a.bearer(func(w http.ResponseWriter, r *http.Request, c store.Client) {
		list, err := a.store.ClientMachines(r.Context(), c, r.URL.Query().Get("customer"))
		if err != nil {
			storeError(w, err)
			return
		}
		out := []v1Machine{}
		for _, m := range list {
			out = append(out, toV1Machine(m))
		}
		writeJSON(w, 200, map[string]any{"machines": out})
	}))
	mux.HandleFunc("GET /api/v1/machines/by-code/{customer}/{code}", a.bearer(func(w http.ResponseWriter, r *http.Request, c store.Client) {
		m, err := a.store.ClientMachineByCode(r.Context(), c, r.PathValue("customer"), r.PathValue("code"))
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, toV1Machine(m))
	}))
	mux.HandleFunc("GET /api/v1/machines/{id}", a.bearerID(func(w http.ResponseWriter, r *http.Request, c store.Client, id string) {
		m, err := a.store.ClientMachine(r.Context(), c, id)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, toV1Machine(m))
	}))
	mux.HandleFunc("GET /api/v1/machines/{id}/revisions", a.bearerID(func(w http.ResponseWriter, r *http.Request, c store.Client, id string) {
		kind := r.URL.Query().Get("kind")
		if kind != "" && kind != "order" && kind != "release" && kind != "live" {
			apiError(w, 400, "kind 須為 order、release 或 live")
			return
		}
		list, err := a.store.ClientRevisions(r.Context(), c, id, kind)
		if err != nil {
			storeError(w, err)
			return
		}
		out := []v1Revision{}
		for _, rev := range list {
			out = append(out, toV1Revision(rev, nil))
		}
		writeJSON(w, 200, map[string]any{"revisions": out})
	}))
	mux.HandleFunc("GET /api/v1/revisions/{id}", a.revision(func(w http.ResponseWriter, r *http.Request, v revisionView) {
		if r.URL.Query().Get("format") == "yaml" {
			b, err := yaml.Marshal(v.doc)
			if err != nil {
				apiError(w, 500, "YAML 序列化失敗")
				return
			}
			w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
			w.Write(b)
			return
		}
		writeJSON(w, 200, map[string]any{"revision": v.meta, "machine": v.machine, "doc": v.doc})
	}))
	mux.HandleFunc("GET /api/v1/revisions/{id}/plan", a.revision(func(w http.ResponseWriter, r *http.Request, v revisionView) {
		device := r.URL.Query().Get("device")
		if device != "" && !hasDevice(v.doc, device) {
			apiError(w, 404, "找不到設備 "+device)
			return
		}
		plan, ok := model.Plan(v.doc, device)
		if !ok {
			apiError(w, 422, "版本文件未通過驗證，無法產生部署計畫")
			return
		}
		if r.URL.Query().Get("strict") == "true" {
			if problems := plan.Strict(); len(problems) > 0 {
				writeJSON(w, 422, map[string]any{"error": "未通過嚴格檢查", "issues": problems})
				return
			}
		}
		writeJSON(w, 200, struct {
			Revision v1Revision `json:"revision"`
			Machine  v1Machine  `json:"machine"`
			model.DeployPlan
		}{v.meta, v.machine, plan})
	}))
	mux.HandleFunc("GET /api/v1/revisions/{id}/hosts", a.revision(func(w http.ResponseWriter, r *http.Request, v revisionView) {
		hosts, ok := model.Hosts(v.doc)
		if !ok {
			apiError(w, 422, "版本文件未通過驗證，無法產生主機清單")
			return
		}
		if r.URL.Query().Get("format") == "ansible" {
			b, err := model.AnsibleInventory(hosts)
			if err != nil {
				apiError(w, 500, "YAML 序列化失敗")
				return
			}
			w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
			w.Write(b)
			return
		}
		writeJSON(w, 200, map[string]any{"revision": v.meta, "machine": v.machine, "hosts": hosts})
	}))
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

type clientHandler func(http.ResponseWriter, *http.Request, store.Client)

func (a *dbAPI) bearer(next clientHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="infralens"`)
			apiError(w, 401, "請以 Authorization: Bearer 提供 API 權杖")
			return
		}
		c, err := a.store.ClientByToken(r.Context(), token)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="infralens", error="invalid_token"`)
			storeError(w, err)
			return
		}
		next(w, r, c)
	}
}

func (a *dbAPI) bearerID(next func(http.ResponseWriter, *http.Request, store.Client, string)) http.HandlerFunc {
	return a.bearer(func(w http.ResponseWriter, r *http.Request, c store.Client) {
		id := r.PathValue("id")
		if !uuidPattern.MatchString(id) {
			apiError(w, 404, store.ErrNotFound.Error())
			return
		}
		next(w, r, c, id)
	})
}

// revisionView is a frozen revision loaded for a /api/v1 read.
type revisionView struct {
	meta    v1Revision
	machine v1Machine
	doc     model.Document
}

// revision loads the revision named in the path, answers conditional requests
// and hands the analyzed document to next. Revisions never change, so the
// ETag combines the stored checksum with the request URI and the build.
func (a *dbAPI) revision(next func(http.ResponseWriter, *http.Request, revisionView)) http.HandlerFunc {
	return a.bearerID(func(w http.ResponseWriter, r *http.Request, c store.Client, id string) {
		rev, sum, err := a.store.ClientRevision(r.Context(), c, id)
		if err != nil {
			storeError(w, err)
			return
		}
		m, err := a.store.ClientMachine(r.Context(), c, rev.MachineID)
		if err != nil {
			storeError(w, err)
			return
		}
		variant := sha256.Sum256([]byte(version + " " + r.URL.RequestURI()))
		etag := `"` + hex.EncodeToString(sum[:12]) + "-" + hex.EncodeToString(variant[:6]) + `"`
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		dec := json.NewDecoder(bytes.NewReader(rev.Document))
		dec.UseNumber()
		var d model.Document
		if err := dec.Decode(&d); err != nil {
			apiError(w, 500, "版本內容無法解析")
			return
		}
		model.Analyze(d) // normalizes numbers before rendering
		next(w, r, revisionView{meta: toV1Revision(rev, sum), machine: toV1Machine(m), doc: d})
	})
}

func hasDevice(d model.Document, id string) bool {
	devices, _ := d["devices"].([]any)
	for _, x := range devices {
		if r, ok := x.(map[string]any); ok && model.Str(r, "id") == id {
			return true
		}
	}
	return false
}

type v1Machine struct {
	ID             string  `json:"id"`
	Customer       string  `json:"customer"`
	Code           string  `json:"code"`
	LiveRevisionID *string `json:"liveRevisionId"`
	LiveRevisionNo *int    `json:"liveRevisionNo"`
}

func toV1Machine(m store.Machine) v1Machine {
	return v1Machine{ID: m.ID, Customer: m.Customer, Code: m.Code, LiveRevisionID: m.LiveRevisionID, LiveRevisionNo: m.LiveRevisionNo}
}

type v1Revision struct {
	ID             string            `json:"id"`
	MachineID      string            `json:"machineId"`
	No             int               `json:"no"`
	Kind           string            `json:"kind"`
	Ref            *string           `json:"ref"`
	BaseRevisionID *string           `json:"baseRevisionId"`
	SchemaVersion  string            `json:"schemaVersion"`
	CreatedBy      string            `json:"createdBy"`
	CreatedAt      time.Time         `json:"createdAt"`
	Items          []string          `json:"items"`
	Activation     *store.Activation `json:"activation,omitempty"`
	SHA256         string            `json:"sha256,omitempty"`
}

// toV1Revision exposes order_ref as ref: the order number of an order freeze
// or the release number of a release freeze.
func toV1Revision(r store.Revision, sum []byte) v1Revision {
	out := v1Revision{
		ID: r.ID, MachineID: r.MachineID, No: r.No, Kind: r.Kind, Ref: r.OrderRef, BaseRevisionID: r.BaseRevisionID,
		SchemaVersion: r.SchemaVersion, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, Items: r.Items, Activation: r.Activation,
	}
	if out.Items == nil {
		out.Items = []string{}
	}
	if sum != nil {
		out.SHA256 = hex.EncodeToString(sum)
	}
	return out
}
