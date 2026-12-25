package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/weya3701/InfraLens/internal/model"
)

type Draft struct {
	DraftInfo
	Customer      string          `json:"customer"`
	Code          string          `json:"code"`
	SchemaVersion string          `json:"schemaVersion"`
	Document      json.RawMessage `json:"doc"`
	// Role is the signed-in user's role on the draft's customer.
	Role string `json:"role"`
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

// getDraft returns the latest save with its resource snapshot taken from the
// current catalog. A save that predates the catalog has its resources
// imported first, so the import writes inside tx.
func getDraft(ctx context.Context, tx pgx.Tx, userID, id string) (Draft, error) {
	var d Draft
	var raw []byte
	err := scanDraftInfo(tx.QueryRow(ctx, draftQuery, id), &d.DraftInfo, &d.Customer, &d.Code, &d.SchemaVersion, &raw)
	if err != nil {
		return d, notFound(err)
	}
	doc, legacy, err := decodeDoc(raw)
	if err != nil {
		return d, err
	}
	if err := syncResources(ctx, tx, userID, doc, legacy, false); err != nil {
		return d, err
	}
	d.Document, err = json.Marshal(doc)
	return d, err
}

func (s *Store) GetDraft(ctx context.Context, actor Actor, id string) (Draft, error) {
	role, err := requireDraft(ctx, s.pool, actor, id, RoleViewer)
	if err != nil {
		return Draft{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback(ctx)
	d, err := getDraft(ctx, tx, actor.ID, id)
	if err != nil {
		return Draft{}, err
	}
	d.Role = role
	return d, tx.Commit(ctx)
}

// CreateDraft opens a draft on a machine. Without doc it starts from the live
// revision; the draft records that revision as its base for later merging.
func (s *Store) CreateDraft(ctx context.Context, actor Actor, machineID, title string, doc []byte) (Draft, error) {
	if _, err := require(ctx, s.pool, actor, machineID, RoleEditor); err != nil {
		return Draft{}, err
	}
	userID := actor.ID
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
	imported := doc != nil
	if doc == nil {
		if live == nil {
			return Draft{}, ErrNoBase
		}
		doc = liveDoc
	}
	draftID, err := insertDraft(ctx, tx, userID, machineID, customer, code, live, title, doc, imported)
	if err != nil {
		return Draft{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Draft{}, err
	}
	return s.GetDraft(ctx, actor, draftID)
}

// insertDraft writes a draft and its first save inside tx. Imports may carry
// any status (e.g. an as-built file); later saves are checked against the
// previous save. A user-supplied document (imported) has its embedded
// resources merged into the catalog; a copy of the live revision follows the
// current catalog instead.
func insertDraft(ctx context.Context, tx pgx.Tx, userID, machineID, customer, code string, live *string, title string, doc []byte, imported bool) (string, error) {
	parsed, legacy, err := decodeDoc(doc)
	if err != nil {
		return "", err
	}
	if err := syncResources(ctx, tx, userID, parsed, legacy, imported); err != nil {
		return "", err
	}
	body, version, err := prepare(customer, code, parsed)
	if err != nil {
		return "", err
	}
	var draftID string
	err = tx.QueryRow(ctx, `
INSERT INTO drafts (machine_id, title, base_revision_id, created_by)
VALUES ($1, $2, $3, $4) RETURNING id`, machineID, title, live, userID).Scan(&draftID)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO draft_saves (draft_id, save_no, schema_version, document, saved_by)
VALUES ($1, 1, $2, $3::jsonb, $4)`, draftID, version, string(body), userID)
	if err != nil {
		return "", err
	}
	return draftID, audit(ctx, tx, userID, machineID, "draft.create", map[string]any{"draftId": draftID, "title": title})
}

// SaveDraft stores a new save when expectedSaveNo is still the latest one.
// Otherwise it returns *ConflictError and writes nothing.
func (s *Store) SaveDraft(ctx context.Context, actor Actor, draftID string, expectedSaveNo int, doc []byte) (Draft, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Draft{}, err
	}
	defer tx.Rollback(ctx)
	role, err := requireDraft(ctx, tx, actor, draftID, RoleEditor)
	if err != nil {
		return Draft{}, err
	}
	userID := actor.ID
	cur, err := lockDraft(ctx, tx, userID, draftID, expectedSaveNo)
	if err != nil {
		var conflict *ConflictError
		if errors.As(err, &conflict) {
			conflict.Current.Role = role
		}
		return Draft{}, err
	}
	parsed, legacy, err := decodeDoc(doc)
	if err != nil {
		return Draft{}, err
	}
	if err := syncResources(ctx, tx, userID, parsed, legacy, false); err != nil {
		return Draft{}, err
	}
	body, version, err := prepare(cur.customer, cur.code, parsed)
	if err != nil {
		return Draft{}, err
	}
	if issues := model.CheckTransitions(cur.doc, parsed); len(issues) > 0 {
		return Draft{}, &ValidationError{Report: model.Report{Issues: issues}}
	}
	if err := writeSave(ctx, tx, draftID, cur.saveNo+1, version, body, userID); err != nil {
		return Draft{}, err
	}
	d, err := getDraft(ctx, tx, userID, draftID)
	if err != nil {
		return Draft{}, err
	}
	d.Role = role
	return d, tx.Commit(ctx)
}

// draftState is a draft locked FOR UPDATE inside a transaction.
type draftState struct {
	machineID, customer, code string
	baseRevisionID            *string
	saveNo                    int
	doc                       model.Document
}

// lockDraft locks an open draft and checks that expectedSaveNo is still its
// latest save; otherwise it returns *ConflictError with the latest save.
// The returned document's resource snapshot is resolved from the catalog, so
// an order freeze or activation freezes the current resources.
func lockDraft(ctx context.Context, tx pgx.Tx, userID, draftID string, expectedSaveNo int) (draftState, error) {
	var st draftState
	var closed bool
	var raw []byte
	// Lock the draft row alone: with a join, a concurrent save that bumps
	// save_no would make PostgreSQL re-check the join and drop the row.
	err := tx.QueryRow(ctx, `
SELECT machine_id, base_revision_id, save_no, closed_at IS NOT NULL
FROM drafts WHERE id = $1 FOR UPDATE`, draftID).Scan(&st.machineID, &st.baseRevisionID, &st.saveNo, &closed)
	if err != nil {
		return st, notFound(err)
	}
	if closed {
		return st, ErrClosed
	}
	if st.saveNo != expectedSaveNo {
		current, err := getDraft(ctx, tx, userID, draftID)
		if err != nil {
			return st, err
		}
		return st, &ConflictError{Current: current}
	}
	err = tx.QueryRow(ctx, `
SELECT c.name, m.code, s.document
FROM draft_saves s
JOIN machines m ON m.id = $2
JOIN customers c ON c.id = m.customer_id
WHERE s.draft_id = $1 AND s.save_no = $3`, draftID, st.machineID, st.saveNo).Scan(&st.customer, &st.code, &raw)
	if err != nil {
		return st, err
	}
	doc, legacy, err := decodeDoc(raw)
	if err != nil {
		return st, err
	}
	if err := syncResources(ctx, tx, userID, doc, legacy, false); err != nil {
		return st, err
	}
	st.doc = doc
	model.Analyze(st.doc) // normalizes numbers for comparisons
	return st, nil
}

func writeSave(ctx context.Context, tx pgx.Tx, draftID string, next int, version string, body []byte, userID string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO draft_saves (draft_id, save_no, schema_version, document, saved_by)
VALUES ($1, $2, $3, $4::jsonb, $5)`, draftID, next, version, string(body), userID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE drafts SET save_no = $2 WHERE id = $1`, draftID, next)
	return err
}
