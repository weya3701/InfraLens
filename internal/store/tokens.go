package store

import (
	"context"
	"errors"
	"strings"
	"time"
)

// API tokens let pipelines and other services read frozen revisions through
// /api/v1 with "Authorization: Bearer <token>". A token is read-only, belongs
// to no user, and is limited to one customer unless created for all of them.
// Only its SHA-256 is stored; the token itself is shown once at creation.

var ErrBadToken = errors.New("API 權杖無效、已過期或已撤銷")

// TokenPrefix marks InfraLens tokens so secret scanners can recognize them.
const TokenPrefix = "ilk_"

const tokenTouch = 5 * time.Minute

type APIToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CustomerID *string    `json:"customerId"`
	Customer   *string    `json:"customer"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	RevokedAt  *time.Time `json:"revokedAt"`
}

// Client is the caller behind a valid API token.
type Client struct {
	TokenID    string
	Name       string
	CustomerID *string
}

const tokenColumns = `
SELECT t.id, t.name, t.customer_id, c.name, u.display_name, t.created_at, t.expires_at, t.last_used_at, t.revoked_at
FROM api_tokens t
JOIN users u ON u.id = t.created_by
LEFT JOIN customers c ON c.id = t.customer_id`

type rowScanner interface{ Scan(...any) error }

func scanToken(row rowScanner) (APIToken, error) {
	var t APIToken
	err := row.Scan(&t.ID, &t.Name, &t.CustomerID, &t.Customer, &t.CreatedBy, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.RevokedAt)
	return t, err
}

// NewToken describes a token to create. CustomerID nil means every customer.
type NewToken struct {
	Name       string
	CustomerID *string
	ExpiresAt  *time.Time
}

// CreateToken issues a token (admins only) and returns it with its secret.
func (s *Store) CreateToken(ctx context.Context, actor Actor, in NewToken) (APIToken, string, error) {
	if err := requireAdmin(&actor); err != nil {
		return APIToken{}, "", err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return APIToken{}, "", &InputError{"權杖名稱必填（100 字以內）"}
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()) {
		return APIToken{}, "", &InputError{"到期時間須晚於現在"}
	}
	raw, err := newToken()
	if err != nil {
		return APIToken{}, "", err
	}
	secret := TokenPrefix + raw
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return APIToken{}, "", err
	}
	defer tx.Rollback(ctx)
	if in.CustomerID != nil {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT true FROM customers WHERE id = $1`, *in.CustomerID).Scan(&ok); err != nil {
			return APIToken{}, "", notFound(err)
		}
	}
	var id string
	if err := tx.QueryRow(ctx, `
INSERT INTO api_tokens (name, token_hash, customer_id, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5) RETURNING id`, in.Name, tokenHash(secret), in.CustomerID, actor.ID, in.ExpiresAt).Scan(&id); err != nil {
		return APIToken{}, "", err
	}
	if err := auditAdmin(ctx, tx, &actor, "token.create", map[string]any{"tokenId": id, "name": in.Name, "customerId": in.CustomerID}); err != nil {
		return APIToken{}, "", err
	}
	t, err := scanToken(tx.QueryRow(ctx, tokenColumns+` WHERE t.id = $1`, id))
	if err != nil {
		return APIToken{}, "", err
	}
	return t, secret, tx.Commit(ctx)
}

// ListTokens lists every token, newest first (admins only).
func (s *Store) ListTokens(ctx context.Context, actor Actor) ([]APIToken, error) {
	if err := requireAdmin(&actor); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, tokenColumns+` ORDER BY t.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeToken stops a token from working at once (admins only).
func (s *Store) RevokeToken(ctx context.Context, actor Actor, id string) error {
	if err := requireAdmin(&actor); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT true FROM api_tokens WHERE id = $1`, id).Scan(&exists); err != nil {
			return notFound(err)
		}
		return nil // already revoked
	}
	if err := auditAdmin(ctx, tx, &actor, "token.revoke", map[string]any{"tokenId": id}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ClientByToken resolves a bearer token. last_used_at is refreshed at most
// every few minutes so reads stay cheap.
func (s *Store) ClientByToken(ctx context.Context, secret string) (Client, error) {
	if !strings.HasPrefix(secret, TokenPrefix) || len(secret) > 200 {
		return Client{}, ErrBadToken
	}
	var c Client
	var last *time.Time
	err := s.pool.QueryRow(ctx, `
SELECT id, name, customer_id, last_used_at FROM api_tokens
WHERE token_hash = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`,
		tokenHash(secret)).Scan(&c.TokenID, &c.Name, &c.CustomerID, &last)
	if err != nil {
		if errors.Is(notFound(err), ErrNotFound) {
			return Client{}, ErrBadToken
		}
		return Client{}, err
	}
	if last == nil || time.Since(*last) > tokenTouch {
		if _, err := s.pool.Exec(ctx, `UPDATE api_tokens SET last_used_at = now() WHERE id = $1`, c.TokenID); err != nil {
			return Client{}, err
		}
	}
	return c, nil
}

// clientScope is the SQL condition limiting machines m to the client's customer.
const clientScope = ` m.archived_at IS NULL AND ($1::uuid IS NULL OR m.customer_id = $1)`

// ClientMachines lists the machines a client may read, optionally of one
// customer (by name).
func (s *Store) ClientMachines(ctx context.Context, c Client, customer string) ([]Machine, error) {
	rows, err := s.pool.Query(ctx, machineColumns+` WHERE`+clientScope+` AND ($2 = '' OR c.name = $2) ORDER BY c.name, m.code`, c.CustomerID, customer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Machine{}
	for rows.Next() {
		m, err := scanMachine(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ClientMachine returns one machine by ID; machines out of scope are not found.
func (s *Store) ClientMachine(ctx context.Context, c Client, id string) (Machine, error) {
	m, err := scanMachine(s.pool.QueryRow(ctx, machineColumns+` WHERE`+clientScope+` AND m.id = $2`, c.CustomerID, id))
	return m, notFound(err)
}

// ClientMachineByCode finds a machine by customer name and machine code, the
// keys a pipeline usually knows.
func (s *Store) ClientMachineByCode(ctx context.Context, c Client, customer, code string) (Machine, error) {
	m, err := scanMachine(s.pool.QueryRow(ctx, machineColumns+` WHERE`+clientScope+` AND c.name = $2 AND m.code = $3`, c.CustomerID, customer, code))
	return m, notFound(err)
}

// ClientRevisions lists a machine's revisions, newest first, optionally of
// one kind (order, release or live).
func (s *Store) ClientRevisions(ctx context.Context, c Client, machineID, kind string) ([]Revision, error) {
	if _, err := s.ClientMachine(ctx, c, machineID); err != nil {
		return nil, err
	}
	all, err := listRevisions(ctx, s.pool, machineID)
	if err != nil || kind == "" {
		return all, err
	}
	out := []Revision{}
	for _, r := range all {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out, nil
}

// ClientRevision returns a frozen revision with its checksum.
func (s *Store) ClientRevision(ctx context.Context, c Client, id string) (Revision, []byte, error) {
	return s.readRevision(ctx, id, func(machineID string) error {
		_, err := s.ClientMachine(ctx, c, machineID)
		return err
	})
}
