// Package store owns every SQL statement and transaction. internal/model stays
// a pure validator; this package calls it before writing documents.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound = errors.New("找不到資料")
	ErrExists   = errors.New("資料已存在")
	ErrNoBase   = errors.New("機台尚無線上版本，建立草稿時須提供文件")
	ErrClosed   = errors.New("草稿已關閉")
)

// Store wraps a connection pool for the infralens_app role.
type Store struct {
	pool *pgxpool.Pool
}

// Open connects and verifies that the database schema matches wantMigration,
// the newest migration this binary was built with. The service never migrates
// on its own; deployments run infra/scripts/db.sh migrate first.
func Open(ctx context.Context, url, wantMigration string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_URL 格式錯誤")
	}
	cfg.MaxConns = 10
	cfg.MaxConnIdleTime = 5 * time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("無法建立資料庫連線：%w", err)
	}
	s := &Store{pool: pool}
	if err := s.checkSchema(ctx, wantMigration); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) checkSchema(ctx context.Context, want string) error {
	var got *string
	err := s.pool.QueryRow(ctx, "SELECT max(version) FROM infralens_meta.schema_migrations").Scan(&got)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && (pgErr.Code == "42P01" || pgErr.Code == "3F000") {
			return fmt.Errorf("資料庫尚未初始化，請先執行 infra/scripts/db.sh migrate")
		}
		return fmt.Errorf("無法連線資料庫：%w", err)
	}
	switch {
	case got == nil:
		return fmt.Errorf("資料庫尚未初始化，請先執行 infra/scripts/db.sh migrate")
	case *got < want:
		return fmt.Errorf("資料庫版本 %s 落後於程式需要的 %s，請先執行 infra/scripts/db.sh migrate", *got, want)
	case *got > want:
		return fmt.Errorf("資料庫版本 %s 比程式新（%s），請更新 InfraLens", *got, want)
	}
	return nil
}

// EnsureUser returns the users.id for subject, creating or renaming it.
func (s *Store) EnsureUser(ctx context.Context, subject, name string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
INSERT INTO users (subject, display_name) VALUES ($1, $2)
ON CONFLICT (subject) DO UPDATE SET display_name = EXCLUDED.display_name
RETURNING id`, subject, name).Scan(&id)
	return id, err
}

func audit(ctx context.Context, tx pgx.Tx, userID, machineID, action string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	_, err := tx.Exec(ctx, `INSERT INTO audit_log (user_id, machine_id, action, detail) VALUES ($1, $2, $3, $4)`,
		userID, machineID, action, detail)
	return err
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
