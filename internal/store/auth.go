package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrBadCredentials = errors.New("帳號或密碼錯誤")
	ErrNoSession      = errors.New("請先登入")
	usernamePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,63}$`)
)

// Session lifetime: sliding idle timeout with an absolute cap.
const (
	SessionIdle     = 12 * time.Hour
	SessionAbsolute = 7 * 24 * time.Hour
	sessionTouch    = 5 * time.Minute
)

type User struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName"`
	Admin       bool      `json:"admin"`
	Disabled    bool      `json:"disabled"`
	CreatedAt   time.Time `json:"createdAt"`
}

type NewUser struct {
	Username    string
	DisplayName string
	Password    string
	Admin       bool
}

// UserPatch changes only the fields that are set.
type UserPatch struct {
	DisplayName *string
	Admin       *bool
	Disabled    *bool
	Password    *string
}

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func validateNewUser(u *NewUser) error {
	u.Username = strings.ToLower(strings.TrimSpace(u.Username))
	u.DisplayName = strings.TrimSpace(u.DisplayName)
	if !usernamePattern.MatchString(u.Username) {
		return errors.New("帳號須為 3 至 64 個小寫英數字，可用 . _ -")
	}
	if u.DisplayName == "" || len(u.DisplayName) > 200 {
		return errors.New("顯示名稱必填")
	}
	return checkPasswordPolicy(u.Password)
}

// InputError is a request the user can fix (HTTP 400).
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

// CreateUser adds a password user. actor nil means a trusted bootstrap tool
// (infralens -create-admin); otherwise the actor must be an admin.
func (s *Store) CreateUser(ctx context.Context, actor *Actor, u NewUser) (User, error) {
	if err := requireAdmin(actor); err != nil {
		return User{}, err
	}
	if err := validateNewUser(&u); err != nil {
		return User{}, &InputError{err.Error()}
	}
	hash, err := hashPassword(u.Password)
	if err != nil {
		return User{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	var out User
	err = tx.QueryRow(ctx, `
INSERT INTO users (subject, username, display_name, is_admin, password_hash, password_changed_at)
VALUES ('password|' || $1, $1, $2, $3, $4, now())
RETURNING id, username, display_name, is_admin, disabled_at IS NOT NULL, created_at`,
		u.Username, u.DisplayName, u.Admin, hash).Scan(&out.ID, &out.Username, &out.DisplayName, &out.Admin, &out.Disabled, &out.CreatedAt)
	if isUniqueViolation(err) {
		return User{}, ErrExists
	} else if err != nil {
		return User{}, err
	}
	if err := auditAdmin(ctx, tx, actor, "user.create", map[string]any{"userId": out.ID, "username": out.Username, "admin": out.Admin}); err != nil {
		return User{}, err
	}
	return out, tx.Commit(ctx)
}

func auditAdmin(ctx context.Context, tx pgx.Tx, actor *Actor, action string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	var userID *string
	if actor != nil {
		userID = &actor.ID
	}
	_, err := tx.Exec(ctx, `INSERT INTO audit_log (user_id, action, detail) VALUES ($1, $2, $3)`, userID, action, detail)
	return err
}

// Login verifies a username and password. Unknown users, wrong passwords and
// disabled accounts all return ErrBadCredentials after similar work.
func (s *Store) Login(ctx context.Context, username, password string) (Actor, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	var a Actor
	var hash *string
	var disabled bool
	err := s.pool.QueryRow(ctx, `
SELECT id, username, display_name, is_admin, password_hash, disabled_at IS NOT NULL
FROM users WHERE username = $1`, username).Scan(&a.ID, &a.Username, &a.DisplayName, &a.Admin, &hash, &disabled)
	if errors.Is(err, pgx.ErrNoRows) || hash == nil {
		verifyPassword(password, dummyHash)
		return Actor{}, ErrBadCredentials
	} else if err != nil {
		return Actor{}, err
	}
	if !verifyPassword(password, *hash) || disabled {
		return Actor{}, ErrBadCredentials
	}
	return a, nil
}

// CreateSession stores a new session and returns its token for the cookie.
func (s *Store) CreateSession(ctx context.Context, a Actor) (string, time.Time, error) {
	token, err := newToken()
	if err != nil {
		return "", time.Time{}, err
	}
	expires := time.Now().Add(SessionIdle)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now() OR created_at < now() - $1::interval`, SessionAbsolute.String()); err != nil {
		return "", time.Time{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`, tokenHash(token), a.ID, expires); err != nil {
		return "", time.Time{}, err
	}
	if err := auditAdmin(ctx, tx, &a, "user.login", nil); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, tx.Commit(ctx)
}

// SessionActor resolves a session token and slides its idle timeout.
func (s *Store) SessionActor(ctx context.Context, token string) (Actor, error) {
	if token == "" || len(token) > 100 {
		return Actor{}, ErrNoSession
	}
	var a Actor
	var lastSeen time.Time
	h := tokenHash(token)
	err := s.pool.QueryRow(ctx, `
SELECT u.id, u.username, u.display_name, u.is_admin, s.last_seen_at
FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.expires_at > now() AND s.created_at > now() - $2::interval
  AND u.disabled_at IS NULL`, h, SessionAbsolute.String()).Scan(&a.ID, &a.Username, &a.DisplayName, &a.Admin, &lastSeen)
	if errors.Is(err, pgx.ErrNoRows) {
		return Actor{}, ErrNoSession
	} else if err != nil {
		return Actor{}, err
	}
	if time.Since(lastSeen) > sessionTouch {
		_, err = s.pool.Exec(ctx, `UPDATE sessions SET last_seen_at = now(), expires_at = $2 WHERE token_hash = $1`, h, time.Now().Add(SessionIdle))
	}
	return a, err
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash(token))
	return err
}

// ChangePassword lets a user replace their own password. Other sessions of
// the user are signed out; the current one stays.
func (s *Store) ChangePassword(ctx context.Context, a Actor, currentToken, current, next string) error {
	var hash *string
	if err := s.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, a.ID).Scan(&hash); err != nil {
		return err
	}
	if hash == nil || !verifyPassword(current, *hash) {
		return ErrBadCredentials
	}
	if err := checkPasswordPolicy(next); err != nil {
		return &InputError{err.Error()}
	}
	newHash, err := hashPassword(next)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2, password_changed_at = now() WHERE id = $1`, a.ID, newHash); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2`, a.ID, tokenHash(currentToken)); err != nil {
		return err
	}
	if err := auditAdmin(ctx, tx, &a, "user.password", nil); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ListUsers(ctx context.Context, actor Actor) ([]User, error) {
	if err := requireAdmin(&actor); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, coalesce(username, subject), display_name, is_admin, disabled_at IS NOT NULL, created_at
FROM users ORDER BY username NULLS LAST, display_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Admin, &u.Disabled, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UpdateUser changes a user. Admins cannot remove their own admin right or
// disable themselves, so the system always keeps an admin who can sign in.
// Disabling or resetting the password signs the user out everywhere.
func (s *Store) UpdateUser(ctx context.Context, actor Actor, id string, p UserPatch) (User, error) {
	if err := requireAdmin(&actor); err != nil {
		return User{}, err
	}
	if id == actor.ID && (p.Admin != nil && !*p.Admin || p.Disabled != nil && *p.Disabled) {
		return User{}, &InputError{"不能取消自己的管理員權限或停用自己"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	detail := map[string]any{"userId": id}
	signOut := false
	if p.DisplayName != nil {
		name := strings.TrimSpace(*p.DisplayName)
		if name == "" || len(name) > 200 {
			return User{}, &InputError{"顯示名稱必填"}
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET display_name = $2 WHERE id = $1`, id, name); err != nil {
			return User{}, err
		}
		detail["displayName"] = name
	}
	if p.Admin != nil {
		if _, err := tx.Exec(ctx, `UPDATE users SET is_admin = $2 WHERE id = $1`, id, *p.Admin); err != nil {
			return User{}, err
		}
		detail["admin"] = *p.Admin
	}
	if p.Disabled != nil {
		if _, err := tx.Exec(ctx, `UPDATE users SET disabled_at = CASE WHEN $2 THEN coalesce(disabled_at, now()) END WHERE id = $1`, id, *p.Disabled); err != nil {
			return User{}, err
		}
		detail["disabled"] = *p.Disabled
		signOut = signOut || *p.Disabled
	}
	if p.Password != nil {
		if err := checkPasswordPolicy(*p.Password); err != nil {
			return User{}, &InputError{err.Error()}
		}
		hash, err := hashPassword(*p.Password)
		if err != nil {
			return User{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2, password_changed_at = now() WHERE id = $1`, id, hash); err != nil {
			return User{}, err
		}
		detail["passwordReset"] = true
		signOut = true
	}
	if signOut {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, id); err != nil {
			return User{}, err
		}
	}
	var u User
	err = tx.QueryRow(ctx, `
SELECT id, coalesce(username, subject), display_name, is_admin, disabled_at IS NOT NULL, created_at
FROM users WHERE id = $1`, id).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Admin, &u.Disabled, &u.CreatedAt)
	if err != nil {
		return User{}, notFound(err)
	}
	if err := auditAdmin(ctx, tx, &actor, "user.update", detail); err != nil {
		return User{}, err
	}
	return u, tx.Commit(ctx)
}

type Customer struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Machines int    `json:"machines"`
	Members  int    `json:"members"`
}

type Member struct {
	UserID      string `json:"userId"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
}

func (s *Store) ListCustomers(ctx context.Context, actor Actor) ([]Customer, error) {
	if err := requireAdmin(&actor); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
SELECT c.id, c.name,
       (SELECT count(*) FROM machines m WHERE m.customer_id = c.id AND m.archived_at IS NULL)::int,
       (SELECT count(*) FROM memberships ms WHERE ms.customer_id = c.id)::int
FROM customers c ORDER BY c.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Customer{}
	for rows.Next() {
		var c Customer
		if err := rows.Scan(&c.ID, &c.Name, &c.Machines, &c.Members); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListMembers(ctx context.Context, actor Actor, customerID string) ([]Member, error) {
	if err := requireAdmin(&actor); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
SELECT u.id, coalesce(u.username, u.subject), u.display_name, ms.role, u.disabled_at IS NOT NULL
FROM memberships ms JOIN users u ON u.id = ms.user_id
WHERE ms.customer_id = $1 ORDER BY u.username`, customerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.UserID, &m.Username, &m.DisplayName, &m.Role, &m.Disabled); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetMember grants or changes a user's role on a customer.
func (s *Store) SetMember(ctx context.Context, actor Actor, customerID, userID, role string) error {
	if err := requireAdmin(&actor); err != nil {
		return err
	}
	if role != RoleViewer && role != RoleEditor && role != RoleApprover {
		return &InputError{"角色須為 viewer、editor 或 approver"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `
INSERT INTO memberships (customer_id, user_id, role) VALUES ($1, $2, $3)
ON CONFLICT (customer_id, user_id) DO UPDATE SET role = EXCLUDED.role`, customerID, userID, role)
	if err != nil {
		var fk interface{ SQLState() string }
		if errors.As(err, &fk) && fk.SQLState() == "23503" {
			return ErrNotFound
		}
		return err
	}
	if err := auditAdmin(ctx, tx, &actor, "member.set", map[string]any{"customerId": customerID, "userId": userID, "role": role}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RemoveMember(ctx context.Context, actor Actor, customerID, userID string) error {
	if err := requireAdmin(&actor); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM memberships WHERE customer_id = $1 AND user_id = $2`, customerID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := auditAdmin(ctx, tx, &actor, "member.remove", map[string]any{"customerId": customerID, "userId": userID}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
