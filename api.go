package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/weya3701/InfraLens/internal/model"
	"github.com/weya3701/InfraLens/internal/store"
)

// dbAPI serves /api/* when DATABASE_URL is configured. Until login exists the
// operator is the local user that started the binary.
type dbAPI struct {
	store  *store.Store
	userID string
}

var (
	uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	codePattern = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,99}$`)
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func apiError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, store.MaxDocument+64<<10)
	dec := json.NewDecoder(r.Body)
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		apiError(w, 400, "請求格式錯誤或超過 4 MiB")
		return false
	}
	return true
}

// storeError maps store errors to HTTP responses without leaking SQL details.
func storeError(w http.ResponseWriter, err error) {
	var invalid *store.ValidationError
	var conflict *store.ConflictError
	var lifecycle *store.LifecycleError
	switch {
	case errors.As(err, &invalid):
		writeJSON(w, 422, map[string]any{"error": invalid.Error(), "report": invalid.Report})
	case errors.As(err, &lifecycle):
		writeJSON(w, 422, map[string]any{"error": lifecycle.Error(), "report": model.Report{Issues: lifecycle.Issues}, "changes": lifecycle.Changes})
	case errors.As(err, &conflict):
		writeJSON(w, 409, map[string]any{"error": conflict.Error(), "current": conflict.Current})
	case errors.Is(err, store.ErrNotFound):
		apiError(w, 404, err.Error())
	case errors.Is(err, store.ErrExists), errors.Is(err, store.ErrClosed), errors.Is(err, store.ErrStaleBase):
		apiError(w, 409, err.Error())
	case errors.Is(err, store.ErrNoBase):
		apiError(w, 400, err.Error())
	default:
		log.Printf("資料庫錯誤：%v", err)
		apiError(w, 500, "資料庫操作失敗")
	}
}

func (a *dbAPI) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"database": a != nil})
	})
	if a == nil {
		mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
			apiError(w, 503, "未設定資料庫，目前為離線模式")
		})
		return mux
	}
	withID := func(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			id := r.PathValue("id")
			if !uuidPattern.MatchString(id) {
				apiError(w, 404, store.ErrNotFound.Error())
				return
			}
			next(w, r, id)
		}
	}
	mux.HandleFunc("GET /api/machines", func(w http.ResponseWriter, r *http.Request) {
		list, err := a.store.ListMachines(r.Context())
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"machines": list})
	})
	mux.HandleFunc("POST /api/machines", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Customer, Code string }
		if !readJSON(w, r, &req) {
			return
		}
		req.Customer = strings.TrimSpace(req.Customer)
		if req.Customer == "" || len(req.Customer) > 200 || !codePattern.MatchString(req.Code) {
			apiError(w, 400, "客戶名稱必填；機台代號須為英數代號，可用 . - _")
			return
		}
		m, err := a.store.CreateMachine(r.Context(), a.userID, req.Customer, req.Code)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 201, m)
	})
	mux.HandleFunc("GET /api/machines/{id}", withID(func(w http.ResponseWriter, r *http.Request, id string) {
		detail, err := a.store.GetMachine(r.Context(), id)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, detail)
	}))
	mux.HandleFunc("POST /api/machines/{id}/drafts", withID(func(w http.ResponseWriter, r *http.Request, id string) {
		var req struct {
			Title string
			Doc   json.RawMessage
		}
		if !readJSON(w, r, &req) {
			return
		}
		req.Title = strings.TrimSpace(req.Title)
		if req.Title == "" || len(req.Title) > 200 {
			apiError(w, 400, "草稿名稱必填")
			return
		}
		var doc []byte
		if len(req.Doc) > 0 && string(req.Doc) != "null" {
			doc = req.Doc
		}
		d, err := a.store.CreateDraft(r.Context(), a.userID, id, req.Title, doc)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 201, d)
	}))
	mux.HandleFunc("GET /api/drafts/{id}", withID(func(w http.ResponseWriter, r *http.Request, id string) {
		d, err := a.store.GetDraft(r.Context(), id)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, d)
	}))
	mux.HandleFunc("PUT /api/drafts/{id}", withID(func(w http.ResponseWriter, r *http.Request, id string) {
		var req struct {
			SaveNo int
			Doc    json.RawMessage
		}
		if !readJSON(w, r, &req) {
			return
		}
		if req.SaveNo < 1 || len(req.Doc) == 0 {
			apiError(w, 400, "須提供 saveNo 與 doc")
			return
		}
		d, err := a.store.SaveDraft(r.Context(), a.userID, id, req.SaveNo, req.Doc)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, d)
	}))
	mux.HandleFunc("POST /api/drafts/{id}/order", withID(func(w http.ResponseWriter, r *http.Request, id string) {
		var req struct {
			SaveNo   int
			OrderRef string
			Items    []string
			DryRun   bool
		}
		if !readJSON(w, r, &req) {
			return
		}
		if req.SaveNo < 1 || len(req.Items) > 1000 {
			apiError(w, 400, "須提供 saveNo 與 items")
			return
		}
		res, err := a.store.Order(r.Context(), a.userID, id, req.SaveNo, req.OrderRef, req.Items, req.DryRun)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, map[bool]int{true: 200, false: 201}[req.DryRun], res)
	}))
	mux.HandleFunc("POST /api/drafts/{id}/activate", withID(func(w http.ResponseWriter, r *http.Request, id string) {
		var req struct {
			SaveNo     int
			Items      []string
			VerifiedBy string
			VerifiedAt string
			Evidence   string
			DryRun     bool
		}
		if !readJSON(w, r, &req) {
			return
		}
		if req.SaveNo < 1 || len(req.Items) > 1000 {
			apiError(w, 400, "須提供 saveNo 與 items")
			return
		}
		res, err := a.store.Activate(r.Context(), a.userID, id, store.ActivationInput{
			SaveNo: req.SaveNo, Items: req.Items, VerifiedBy: req.VerifiedBy,
			VerifiedAt: req.VerifiedAt, Evidence: req.Evidence, DryRun: req.DryRun,
		})
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, map[bool]int{true: 200, false: 201}[req.DryRun], res)
	}))
	mux.HandleFunc("GET /api/revisions/{id}", withID(func(w http.ResponseWriter, r *http.Request, id string) {
		rev, err := a.store.GetRevision(r.Context(), id)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, rev)
	}))
	return mux
}

// openDatabase connects with a bounded timeout and registers the local operator.
func openDatabase(url, wantMigration, subject, name string) (*dbAPI, *store.Store, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := store.Open(ctx, url, wantMigration)
	if err != nil {
		return nil, nil, err
	}
	userID, err := st.EnsureUser(ctx, subject, name)
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	return &dbAPI{store: st, userID: userID}, st, nil
}
