package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

type Draft struct {
	DraftInfo
	Customer      string          `json:"customer"`
	Code          string          `json:"code"`
	SchemaVersion string          `json:"schemaVersion"`
	Document      json.RawMessage `json:"doc"`
}

// ConflictError means the draft was saved by someone else after the caller
// opened it. Current holds the latest save so the caller can merge.
type ConflictError struct {
	Current Draft
}

func (e *ConflictError) Error() string { return "草稿已被他人更新" }

const draftInfoColumns = `
SELECT d.id, d.machine_id, d.title, d.base_revision_id, d.save_no,
       cu.display_name, d.created_at, su.display_name, s.saved_at
FROM drafts d
JOIN draft_saves s ON s.draft_id = d.id AND s.save_no = d.save_no
JOIN users cu ON cu.id = d.created_by
JOIN users su ON su.id = s.saved_by`

func scanDraftInfo(row pgx.Row, d *DraftInfo, extra ...any) error {
	return row.Scan(append([]any{&d.ID, &d.MachineID, &d.Title, &d.BaseRevisionID, &d.SaveNo,
		&d.CreatedBy, &d.CreatedAt, &d.SavedBy, &d.SavedAt}, extra...)...)
}

const draftQuery = `
SELECT d.id, d.machine_id, d.title, d.base_revision_id, d.save_no,
       cu.display_name, d.created_at, su.display_name, s.saved_at,
       c.name, m.code, s.schema_version, s.document
FROM drafts d
JOIN draft_saves s ON s.draft_id = d.id AND s.save_no = d.save_no
JOIN users cu ON cu.id = d.created_by
JOIN users su ON su.id = s.saved_by
JOIN machines m ON m.id = d.machine_id
JOIN customers c ON c.id = m.customer_id
WHERE d.id = $1`

func getDraft(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id string) (Draft, error) {
	var d Draft
	err := scanDraftInfo(q.QueryRow(ctx, draftQuery, id), &d.DraftInfo, &d.Customer, &d.Code, &d.SchemaVersion, &d.Document)
	return d, notFound(err)
}

func (s *Store) GetDraft(ctx context.Context, id string) (Draft, error) {
	return getDraft(ctx, s.pool, id)
}

// CreateDraft opens a draft on a machine. Without doc it starts from the live
// revision; the draft records that revision as its base for later merging.
func (s *Store) CreateDraft(ctx context.Context, userID, machineID, title string, doc []byte) (Draft, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback(ctx)
	var customer, code string
	var live *string
	var liveDoc []byte
	err = tx.QueryRow(ctx, `
SELECT c.name, m.code, m.live_revision_id, r.document
FROM machines m
JOIN customers c ON c.id = m.customer_id
LEFT JOIN revisions r ON r.id = m.live_revision_id
WHERE m.id = $1 AND m.archived_at IS NULL`, machineID).Scan(&customer, &code, &live, &liveDoc)
	if err != nil {
		return Draft{}, notFound(err)
	}
	if doc == nil {
		if live == nil {
			return Draft{}, ErrNoBase
		}
		doc = liveDoc
	}
	body, version, err := prepare(customer, code, doc)
	if err != nil {
		return Draft{}, err
	}
	var draftID string
	err = tx.QueryRow(ctx, `
INSERT INTO drafts (machine_id, title, base_revision_id, created_by)
VALUES ($1, $2, $3, $4) RETURNING id`, machineID, title, live, userID).Scan(&draftID)
	if err != nil {
		return Draft{}, err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO draft_saves (draft_id, save_no, schema_version, document, saved_by)
VALUES ($1, 1, $2, $3::jsonb, $4)`, draftID, version, string(body), userID)
	if err != nil {
		return Draft{}, err
	}
	if err := audit(ctx, tx, userID, machineID, "draft.create", map[string]any{"draftId": draftID, "title": title}); err != nil {
		return Draft{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Draft{}, err
	}
	return s.GetDraft(ctx, draftID)
}

// SaveDraft stores a new save when expectedSaveNo is still the latest one.
// Otherwise it returns *ConflictError and writes nothing.
func (s *Store) SaveDraft(ctx context.Context, userID, draftID string, expectedSaveNo int, doc []byte) (Draft, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback(ctx)
	var saveNo int
	var closed bool
	var customer, code string
	err = tx.QueryRow(ctx, `
SELECT d.save_no, d.closed_at IS NOT NULL, c.name, m.code
FROM drafts d
JOIN machines m ON m.id = d.machine_id
JOIN customers c ON c.id = m.customer_id
WHERE d.id = $1
FOR UPDATE OF d`, draftID).Scan(&saveNo, &closed, &customer, &code)
	if err != nil {
		return Draft{}, notFound(err)
	}
	if closed {
		return Draft{}, ErrClosed
	}
	if saveNo != expectedSaveNo {
		current, err := getDraft(ctx, tx, draftID)
		if err != nil {
			return Draft{}, err
		}
		return Draft{}, &ConflictError{Current: current}
	}
	body, version, err := prepare(customer, code, doc)
	if err != nil {
		return Draft{}, err
	}
	next := saveNo + 1
	_, err = tx.Exec(ctx, `
INSERT INTO draft_saves (draft_id, save_no, schema_version, document, saved_by)
VALUES ($1, $2, $3, $4::jsonb, $5)`, draftID, next, version, string(body), userID)
	if err != nil {
		return Draft{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE drafts SET save_no = $2 WHERE id = $1`, draftID, next); err != nil {
		return Draft{}, err
	}
	d, err := getDraft(ctx, tx, draftID)
	if err != nil {
		return Draft{}, err
	}
	return d, tx.Commit(ctx)
}
