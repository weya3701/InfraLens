package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/weya3701/InfraLens/internal/model"
	"github.com/weya3701/InfraLens/internal/store"
)

const sessionCookie = "infralens_session"

// dbAPI serves /api/* when DATABASE_URL is configured. Every endpoint except
// status and login needs a session; roles are enforced by internal/store.
type dbAPI struct {
	store   *store.Store
	limiter *limiter
	// site decides whether session cookies are marked Secure.
	site site
}

var (
	uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	codePattern = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,99}$`)
)

// limiter locks a username for a minute after repeated failed logins.
type limiter struct {
	mu    sync.Mutex
	fails map[string]*attempts
}

type attempts struct {
	count int
	until time.Time
}

const (
	maxFailures = 5
	lockout     = time.Minute
)

func newLimiter() *limiter { return &limiter{fails: map[string]*attempts{}} }

func (l *limiter) blocked(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if a := l.fails[key]; a != nil && time.Now().Before(a.until) {
		return time.Until(a.until)
	}
	return 0
}

func (l *limiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.fails[key]
	if a == nil {
		a = &attempts{}
		l.fails[key] = a
	}
	a.count++
	if a.count >= maxFailures {
		a.count, a.until = 0, time.Now().Add(lockout)
	}
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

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
	var input *store.InputError
	switch {
	case errors.As(err, &invalid):
		writeJSON(w, 422, map[string]any{"error": invalid.Error(), "report": invalid.Report})
	case errors.As(err, &lifecycle):
		writeJSON(w, 422, map[string]any{"error": lifecycle.Error(), "report": model.Report{Issues: lifecycle.Issues}, "changes": lifecycle.Changes})
	case errors.As(err, &conflict):
		writeJSON(w, 409, map[string]any{"error": conflict.Error(), "current": conflict.Current})
	case errors.As(err, &input):
		apiError(w, 400, input.Error())
	case errors.Is(err, store.ErrNoSession), errors.Is(err, store.ErrBadToken):
		apiError(w, 401, err.Error())
	case errors.Is(err, store.ErrBadCredentials):
		apiError(w, 400, err.Error())
	case errors.Is(err, store.ErrForbidden):
		apiError(w, 403, err.Error())
	case errors.Is(err, store.ErrNotFound):
		apiError(w, 404, err.Error())
	case errors.Is(err, store.ErrExists), errors.Is(err, store.ErrClosed), errors.Is(err, store.ErrStaleBase),
		errors.Is(err, store.ErrMachineLive), errors.Is(err, store.ErrMachineNotLive), errors.Is(err, store.ErrInUse):
		apiError(w, 409, err.Error())
	case errors.Is(err, store.ErrNoBase):
		apiError(w, 400, err.Error())
	default:
		log.Printf("資料庫錯誤：%v", err)
		apiError(w, 500, "資料庫操作失敗")
	}
}

func (a *dbAPI) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   a.site.secure(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func sessionToken(r *http.Request) string {
	if c, err := r.Cookie(sessionCookie); err == nil {
		return c.Value
	}
	return ""
}

type authed func(http.ResponseWriter, *http.Request, store.Actor)

func (a *dbAPI) auth(next authed) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, err := a.store.SessionActor(r.Context(), sessionToken(r))
		if err != nil {
			storeError(w, err)
			return
		}
		next(w, r, actor)
	}
}

func (a *dbAPI) authID(next func(http.ResponseWriter, *http.Request, store.Actor, string)) http.HandlerFunc {
	return a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		id := r.PathValue("id")
		if !uuidPattern.MatchString(id) {
			apiError(w, 404, store.ErrNotFound.Error())
			return
		}
		next(w, r, actor, id)
	})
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

	// --- 登入與帳號 ---
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Username, Password string }
		if !readJSON(w, r, &req) {
			return
		}
		key := strings.ToLower(strings.TrimSpace(req.Username))
		if wait := a.limiter.blocked(key); wait > 0 {
			apiError(w, 429, fmt.Sprintf("嘗試次數過多，請 %d 秒後再試", int(wait.Seconds())+1))
			return
		}
		actor, err := a.store.Login(r.Context(), req.Username, req.Password)
		if errors.Is(err, store.ErrBadCredentials) {
			a.limiter.fail(key)
		}
		if err != nil {
			storeError(w, err)
			return
		}
		a.limiter.reset(key)
		token, _, err := a.store.CreateSession(r.Context(), actor)
		if err != nil {
			storeError(w, err)
			return
		}
		a.setSessionCookie(w, r, token, int(store.SessionAbsolute.Seconds()))
		writeJSON(w, 200, map[string]any{"user": actor})
	})
	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		if token := sessionToken(r); token != "" {
			if err := a.store.DeleteSession(r.Context(), token); err != nil {
				storeError(w, err)
				return
			}
		}
		a.setSessionCookie(w, r, "", -1)
		writeJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("GET /api/me", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		writeJSON(w, 200, map[string]any{"user": actor})
	}))
	mux.HandleFunc("POST /api/me/password", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		var req struct{ Current, Next string }
		if !readJSON(w, r, &req) {
			return
		}
		if err := a.store.ChangePassword(r.Context(), actor, sessionToken(r), req.Current, req.Next); err != nil {
			if errors.Is(err, store.ErrBadCredentials) {
				apiError(w, 400, "目前密碼不正確")
				return
			}
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{})
	}))

	// --- 系統管理（僅管理員）---
	mux.HandleFunc("GET /api/users", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		users, err := a.store.ListUsers(r.Context(), actor)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"users": users})
	}))
	mux.HandleFunc("POST /api/users", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		var req struct {
			Username, DisplayName, Password string
			Admin                           bool
		}
		if !readJSON(w, r, &req) {
			return
		}
		u, err := a.store.CreateUser(r.Context(), &actor, store.NewUser{Username: req.Username, DisplayName: req.DisplayName, Password: req.Password, Admin: req.Admin})
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 201, u)
	}))
	mux.HandleFunc("PATCH /api/users/{id}", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
		var req store.UserPatch
		if !readJSON(w, r, &req) {
			return
		}
		u, err := a.store.UpdateUser(r.Context(), actor, id, req)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, u)
	}))
	mux.HandleFunc("GET /api/customers", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		list, err := a.store.ListCustomers(r.Context(), actor)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"customers": list})
	}))
	mux.HandleFunc("GET /api/customers/{id}/members", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
		list, err := a.store.ListMembers(r.Context(), actor, id)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"members": list})
	}))
	member := func(next func(http.ResponseWriter, *http.Request, store.Actor, string, string)) http.HandlerFunc {
		return a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
			userID := r.PathValue("user")
			if !uuidPattern.MatchString(userID) {
				apiError(w, 404, store.ErrNotFound.Error())
				return
			}
			next(w, r, actor, id, userID)
		})
	}
	mux.HandleFunc("PUT /api/customers/{id}/members/{user}", member(func(w http.ResponseWriter, r *http.Request, actor store.Actor, customerID, userID string) {
		var req struct{ Role string }
		if !readJSON(w, r, &req) {
			return
		}
		if err := a.store.SetMember(r.Context(), actor, customerID, userID, req.Role); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{})
	}))
	mux.HandleFunc("DELETE /api/customers/{id}/members/{user}", member(func(w http.ResponseWriter, r *http.Request, actor store.Actor, customerID, userID string) {
		if err := a.store.RemoveMember(r.Context(), actor, customerID, userID); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{})
	}))

	// --- 機台、草稿與版本 ---
	mux.HandleFunc("GET /api/machines", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		list, err := a.store.ListMachines(r.Context(), actor)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"machines": list})
	}))
	mux.HandleFunc("POST /api/machines", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		var req struct {
			Customer, Code, Title string
			Doc                   json.RawMessage
		}
		if !readJSON(w, r, &req) {
			return
		}
		req.Customer, req.Title = strings.TrimSpace(req.Customer), strings.TrimSpace(req.Title)
		if req.Customer == "" || len(req.Customer) > 200 || !codePattern.MatchString(req.Code) {
			apiError(w, 400, "客戶名稱必填；機台代號須為英數代號，可用 . - _")
			return
		}
		var doc []byte
		if len(req.Doc) > 0 && string(req.Doc) != "null" {
			doc = req.Doc
			if req.Title == "" {
				req.Title = "首次建置"
			}
			if len(req.Title) > 200 {
				apiError(w, 400, "草稿名稱過長")
				return
			}
		}
		// With doc, the machine and its first draft are created together.
		m, d, err := a.store.RegisterMachine(r.Context(), actor, req.Customer, req.Code, req.Title, doc)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 201, struct {
			store.Machine
			Draft *store.Draft `json:"draft,omitempty"`
		}{m, d})
	}))
	mux.HandleFunc("GET /api/machines/{id}", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
		detail, err := a.store.GetMachine(r.Context(), actor, id)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, detail)
	}))
	mux.HandleFunc("DELETE /api/machines/{id}", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
		if err := a.store.DeleteMachine(r.Context(), actor, id); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{})
	}))
	mux.HandleFunc("POST /api/machines/{id}/unpublish", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
		var req struct{ Reason string }
		if !readJSON(w, r, &req) {
			return
		}
		req.Reason = strings.TrimSpace(req.Reason)
		if req.Reason == "" || len(req.Reason) > 500 {
			apiError(w, 400, "請填寫退回原因（500 字以內）")
			return
		}
		m, err := a.store.Unpublish(r.Context(), actor, id, req.Reason)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, m)
	}))
	mux.HandleFunc("POST /api/machines/{id}/drafts", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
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
		d, err := a.store.CreateDraft(r.Context(), actor, id, req.Title, doc)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 201, d)
	}))
	mux.HandleFunc("GET /api/drafts/{id}", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
		d, err := a.store.GetDraft(r.Context(), actor, id)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, d)
	}))
	mux.HandleFunc("PUT /api/drafts/{id}", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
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
		d, err := a.store.SaveDraft(r.Context(), actor, id, req.SaveNo, req.Doc)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, d)
	}))
	mux.HandleFunc("POST /api/drafts/{id}/order", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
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
		res, err := a.store.Order(r.Context(), actor, id, req.SaveNo, req.OrderRef, req.Items, req.DryRun)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, map[bool]int{true: 200, false: 201}[req.DryRun], res)
	}))
	mux.HandleFunc("POST /api/drafts/{id}/activate", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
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
		res, err := a.store.Activate(r.Context(), actor, id, store.ActivationInput{
			SaveNo: req.SaveNo, Items: req.Items, VerifiedBy: req.VerifiedBy,
			VerifiedAt: req.VerifiedAt, Evidence: req.Evidence, DryRun: req.DryRun,
		})
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, map[bool]int{true: 200, false: 201}[req.DryRun], res)
	}))
	// --- 中央部署資源目錄 ---
	mux.HandleFunc("GET /api/catalog", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		c, err := a.store.GetCatalog(r.Context(), actor)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, c)
	}))
	mux.HandleFunc("PUT /api/catalog/{kind}/{id}", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			apiError(w, 400, "請求格式錯誤或過大")
			return
		}
		item, err := a.store.PutCatalogItem(r.Context(), actor, r.PathValue("kind"), r.PathValue("id"), body)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, item)
	}))
	mux.HandleFunc("DELETE /api/catalog/{kind}/{id}", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		if err := a.store.DeleteCatalogItem(r.Context(), actor, r.PathValue("kind"), r.PathValue("id")); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{})
	}))
	// --- 自訂設備類別 ---
	mux.HandleFunc("GET /api/device-kinds", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		kinds, err := a.store.ListDeviceKinds(r.Context(), actor)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"kinds": kinds})
	}))
	mux.HandleFunc("PUT /api/device-kinds/{id}", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		var req struct{ Name, Base string }
		if !readJSON(w, r, &req) {
			return
		}
		k, err := a.store.PutDeviceKind(r.Context(), actor, store.DeviceKind{ID: r.PathValue("id"), Name: req.Name, Base: req.Base})
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, k)
	}))
	mux.HandleFunc("DELETE /api/device-kinds/{id}", a.auth(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		if err := a.store.DeleteDeviceKind(r.Context(), actor, r.PathValue("id")); err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{})
	}))
	mux.HandleFunc("GET /api/revisions/{id}", a.authID(func(w http.ResponseWriter, r *http.Request, actor store.Actor, id string) {
		rev, err := a.store.GetRevision(r.Context(), actor, id)
		if err != nil {
			storeError(w, err)
			return
		}
		writeJSON(w, 200, rev)
	}))
	a.integrationRoutes(mux)
	return mux
}

// openDatabase connects with a bounded timeout and checks the schema version.
func openDatabase(url, wantMigration string) (*dbAPI, *store.Store, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := store.Open(ctx, url, wantMigration)
	if err != nil {
		return nil, nil, err
	}
	return &dbAPI{store: st, limiter: newLimiter()}, st, nil
}
