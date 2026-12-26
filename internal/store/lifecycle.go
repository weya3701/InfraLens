package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/weya3701/InfraLens/internal/model"
)

var (
	// ErrStaleBase means the live revision moved after the draft was created.
	// Merging the newer live revision into the draft is not implemented yet.
	ErrStaleBase = errors.New("線上版本已在草稿建立後更新，請由目前線上版建立新草稿後再上線")
	ErrChecksum  = errors.New("版本內容與校驗碼不符")
)

// LifecycleError rejects an order freeze or activation; nothing was written.
type LifecycleError struct {
	Issues  []model.Issue
	Changes []model.Change
}

func (e *LifecycleError) Error() string { return "未通過檢查" }

type Activation struct {
	PreviousRevisionID *string   `json:"previousRevisionId"`
	VerifiedBy         string    `json:"verifiedBy"`
	VerifiedAt         time.Time `json:"verifiedAt"`
	Evidence           string    `json:"evidence"`
}

type Revision struct {
	ID             string          `json:"id"`
	MachineID      string          `json:"machineId"`
	No             int             `json:"no"`
	Kind           string          `json:"kind"`
	BaseRevisionID *string         `json:"baseRevisionId"`
	OrderRef       *string         `json:"orderRef"`
	SchemaVersion  string          `json:"schemaVersion"`
	CreatedBy      string          `json:"createdBy"`
	CreatedAt      time.Time       `json:"createdAt"`
	Items          []string        `json:"items"`
	Activation     *Activation     `json:"activation,omitempty"`
	Document       json.RawMessage `json:"doc,omitempty"`
}

const revisionColumns = `
SELECT r.id, r.machine_id, r.revision_no, r.kind, r.base_revision_id, r.order_ref, r.schema_version,
       u.display_name, r.created_at,
       coalesce((SELECT array_agg(i.object_id ORDER BY i.object_id) FROM revision_items i WHERE i.revision_id = r.id), '{}'),
       a.previous_revision_id, a.verified_by, a.verified_at, a.evidence
FROM revisions r
JOIN users u ON u.id = r.created_by
LEFT JOIN activations a ON a.revision_id = r.id`

func scanRevision(row pgx.Row, extra ...any) (Revision, error) {
	var r Revision
	var prev, by, evidence *string
	var at *time.Time
	err := row.Scan(append([]any{&r.ID, &r.MachineID, &r.No, &r.Kind, &r.BaseRevisionID, &r.OrderRef, &r.SchemaVersion,
		&r.CreatedBy, &r.CreatedAt, &r.Items, &prev, &by, &at, &evidence}, extra...)...)
	if err == nil && by != nil {
		r.Activation = &Activation{PreviousRevisionID: prev, VerifiedBy: *by, VerifiedAt: *at, Evidence: *evidence}
	}
	return r, err
}

func listRevisions(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, machineID string) ([]Revision, error) {
	rows, err := q.Query(ctx, revisionColumns+` WHERE r.machine_id = $1 ORDER BY r.revision_no DESC`, machineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Revision{}
	for rows.Next() {
		r, err := scanRevision(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRevision returns a frozen revision after verifying its checksum.
func (s *Store) GetRevision(ctx context.Context, actor Actor, id string) (Revision, error) {
	r, _, err := s.readRevision(ctx, id, func(machineID string) error {
		_, err := require(ctx, s.pool, actor, machineID, RoleViewer)
		return err
	})
	return r, err
}

// readRevision loads a revision, lets allow check access to its machine, then
// verifies the stored checksum and upgrades the document. It also returns the
// checksum, which clients may use as an ETag.
func (s *Store) readRevision(ctx context.Context, id string, allow func(machineID string) error) (Revision, []byte, error) {
	var raw, sum []byte
	query := strings.Replace(revisionColumns, "\nFROM revisions r", ", r.document, r.sha256\nFROM revisions r", 1)
	r, err := scanRevision(s.pool.QueryRow(ctx, query+` WHERE r.id = $1`, id), &raw, &sum)
	if err != nil {
		return Revision{}, nil, notFound(err)
	}
	if err := allow(r.MachineID); err != nil {
		return Revision{}, nil, err
	}
	got, err := checksum(raw)
	if err != nil || !bytes.Equal(got, sum) {
		log.Printf("revision %s checksum mismatch", id)
		return Revision{}, nil, ErrChecksum
	}
	r.Document, err = upgraded(raw)
	return r, sum, err
}

// lockForLifecycle locks the machine first, then the draft, the same order
// every lifecycle operation uses, so concurrent activations serialize.
func lockForLifecycle(ctx context.Context, tx pgx.Tx, userID, draftID string, saveNo int) (draftState, *string, error) {
	var machineID string
	if err := tx.QueryRow(ctx, `SELECT machine_id FROM drafts WHERE id = $1`, draftID).Scan(&machineID); err != nil {
		return draftState{}, nil, notFound(err)
	}
	var live *string
	if err := tx.QueryRow(ctx, `SELECT live_revision_id FROM machines WHERE id = $1 FOR UPDATE`, machineID).Scan(&live); err != nil {
		return draftState{}, nil, err
	}
	st, err := lockDraft(ctx, tx, userID, draftID, saveNo)
	return st, live, err
}

func insertRevision(ctx context.Context, tx pgx.Tx, st draftState, kind string, base *string, orderRef *string, version string, body []byte, items []string, userID string) (string, int, error) {
	sum, err := checksum(body)
	if err != nil {
		return "", 0, err
	}
	var id string
	var no int
	err = tx.QueryRow(ctx, `
INSERT INTO revisions (machine_id, revision_no, kind, base_revision_id, order_ref, schema_version, document, sha256, created_by)
SELECT $1, coalesce(max(revision_no), 0) + 1, $2, $3, $4, $5, $6::jsonb, $7, $8
FROM revisions WHERE machine_id = $1
RETURNING id, revision_no`, st.machineID, kind, base, orderRef, version, string(body), sum, userID).Scan(&id, &no)
	if err != nil {
		return "", 0, err
	}
	for _, item := range items {
		group := "devices"
		if r := model.Item(st.doc, item); r != nil {
			if _, isRack := r["capacityU"]; isRack {
				group = "racks"
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO revision_items (revision_id, object_group, object_id) VALUES ($1, $2, $3)`, id, group, item); err != nil {
			return "", 0, err
		}
	}
	return id, no, nil
}

func blockingIssues(issues []model.Issue) bool {
	for _, i := range issues {
		if !i.Warning {
			return true
		}
	}
	return false
}

type OrderResult struct {
	Issues   []model.Issue `json:"issues"`
	Draft    *Draft        `json:"draft,omitempty"`
	Revision *Revision     `json:"revision,omitempty"`
}

// Order freezes an order baseline from the draft: the selected racks and
// devices become "ordered", an immutable order revision is written and the
// draft gets a new save. With dryRun it only reports the checks.
func (s *Store) Order(ctx context.Context, actor Actor, draftID string, saveNo int, orderRef string, items []string, dryRun bool) (OrderResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return OrderResult{}, err
	}
	defer tx.Rollback(ctx)
	role, err := requireDraft(ctx, tx, actor, draftID, RoleApprover)
	if err != nil {
		return OrderResult{}, err
	}
	userID := actor.ID
	st, _, err := lockForLifecycle(ctx, tx, userID, draftID, saveNo)
	if err != nil {
		return OrderResult{}, err
	}
	issues := model.CheckOrder(st.doc, items)
	orderRef = strings.TrimSpace(orderRef)
	if orderRef == "" || len(orderRef) > 200 {
		issues = append(issues, model.Issue{Code: "L13", Path: "orderRef", Message: "請填寫訂單編號"})
	}
	if dryRun {
		return OrderResult{Issues: issues}, nil
	}
	if blockingIssues(issues) {
		return OrderResult{}, &LifecycleError{Issues: issues}
	}
	model.ApplyOrder(st.doc, items)
	body, version, err := prepare(st.customer, st.code, st.doc)
	if err != nil {
		return OrderResult{}, err
	}
	revID, revNo, err := insertRevision(ctx, tx, st, "order", st.baseRevisionID, &orderRef, version, body, items, userID)
	if err != nil {
		return OrderResult{}, err
	}
	if err := writeSave(ctx, tx, draftID, st.saveNo+1, version, body, userID); err != nil {
		return OrderResult{}, err
	}
	if err := audit(ctx, tx, userID, st.machineID, "order.freeze", map[string]any{
		"draftId": draftID, "revisionNo": revNo, "orderRef": orderRef, "items": items,
	}); err != nil {
		return OrderResult{}, err
	}
	d, err := getDraft(ctx, tx, userID, draftID)
	if err != nil {
		return OrderResult{}, err
	}
	d.Role = role
	rev, err := scanRevision(tx.QueryRow(ctx, revisionColumns+` WHERE r.id = $1`, revID))
	if err != nil {
		return OrderResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OrderResult{}, err
	}
	return OrderResult{Issues: issues, Draft: &d, Revision: &rev}, nil
}

// Release freezes a software deployment baseline from the draft: an
// immutable release revision that pipelines read through /api/v1. Statuses
// and the live revision are untouched and the draft stays open; like an order
// freeze it writes a new save holding the frozen resource snapshot.
func (s *Store) Release(ctx context.Context, actor Actor, draftID string, saveNo int, releaseRef string, dryRun bool) (OrderResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return OrderResult{}, err
	}
	defer tx.Rollback(ctx)
	role, err := requireDraft(ctx, tx, actor, draftID, RoleApprover)
	if err != nil {
		return OrderResult{}, err
	}
	userID := actor.ID
	st, _, err := lockForLifecycle(ctx, tx, userID, draftID, saveNo)
	if err != nil {
		return OrderResult{}, err
	}
	issues := model.CheckRelease(st.doc)
	releaseRef = strings.TrimSpace(releaseRef)
	if releaseRef == "" || len(releaseRef) > 200 {
		issues = append(issues, model.Issue{Code: "L32", Path: "releaseRef", Message: "請填寫發佈單號"})
	}
	if dryRun {
		return OrderResult{Issues: issues}, nil
	}
	if blockingIssues(issues) {
		return OrderResult{}, &LifecycleError{Issues: issues}
	}
	body, version, err := prepare(st.customer, st.code, st.doc)
	if err != nil {
		return OrderResult{}, err
	}
	revID, revNo, err := insertRevision(ctx, tx, st, "release", st.baseRevisionID, &releaseRef, version, body, nil, userID)
	if err != nil {
		return OrderResult{}, err
	}
	if err := writeSave(ctx, tx, draftID, st.saveNo+1, version, body, userID); err != nil {
		return OrderResult{}, err
	}
	if err := audit(ctx, tx, userID, st.machineID, "release.freeze", map[string]any{
		"draftId": draftID, "revisionNo": revNo, "releaseRef": releaseRef,
	}); err != nil {
		return OrderResult{}, err
	}
	d, err := getDraft(ctx, tx, userID, draftID)
	if err != nil {
		return OrderResult{}, err
	}
	d.Role = role
	rev, err := scanRevision(tx.QueryRow(ctx, revisionColumns+` WHERE r.id = $1`, revID))
	if err != nil {
		return OrderResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OrderResult{}, err
	}
	return OrderResult{Issues: issues, Draft: &d, Revision: &rev}, nil
}

type ActivationInput struct {
	SaveNo     int
	Items      []string
	VerifiedBy string
	VerifiedAt string
	Evidence   string
	DryRun     bool
}

type ActivationResult struct {
	Issues   []model.Issue  `json:"issues"`
	Changes  []model.Change `json:"changes"`
	Revision *Revision      `json:"revision,omitempty"`
	Machine  *Machine       `json:"machine,omitempty"`
}

// changes compares each batch item with the latest order baseline that
// contains it.
func changes(ctx context.Context, tx pgx.Tx, st draftState, items []string) ([]model.Change, error) {
	out := []model.Change{}
	cache := map[string]model.Document{}
	for _, id := range items {
		current := model.Item(st.doc, id)
		if current == nil {
			continue
		}
		var revID string
		var raw []byte
		err := tx.QueryRow(ctx, `
SELECT r.id, r.document FROM revision_items i
JOIN revisions r ON r.id = i.revision_id
WHERE r.machine_id = $1 AND r.kind = 'order' AND i.object_id = $2
ORDER BY r.revision_no DESC LIMIT 1`, st.machineID, id).Scan(&revID, &raw)
		if errors.Is(err, pgx.ErrNoRows) {
			out = append(out, model.Diff(id, nil, current)...)
			continue
		} else if err != nil {
			return nil, err
		}
		doc := cache[revID]
		if doc == nil {
			if doc, err = decode(raw); err != nil {
				return nil, err
			}
			model.Analyze(doc)
			cache[revID] = doc
		}
		out = append(out, model.Diff(id, model.Item(doc, id), current)...)
	}
	return out, nil
}

// Activate puts a batch live in one transaction: it checks that the draft is
// based on the current live revision, runs every check, marks the batch live,
// writes the revision, its items and the verification, switches the machine's
// live revision, closes the draft and records the audit entry.
func (s *Store) Activate(ctx context.Context, actor Actor, draftID string, in ActivationInput) (ActivationResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ActivationResult{}, err
	}
	defer tx.Rollback(ctx)
	role, err := requireDraft(ctx, tx, actor, draftID, RoleApprover)
	if err != nil {
		return ActivationResult{}, err
	}
	userID := actor.ID
	st, live, err := lockForLifecycle(ctx, tx, userID, draftID, in.SaveNo)
	if err != nil {
		return ActivationResult{}, err
	}
	if (live == nil) != (st.baseRevisionID == nil) || live != nil && *live != *st.baseRevisionID {
		return ActivationResult{}, ErrStaleBase
	}
	issues := model.CheckActivation(st.doc, in.Items)
	in.VerifiedBy, in.Evidence = strings.TrimSpace(in.VerifiedBy), strings.TrimSpace(in.Evidence)
	if in.VerifiedBy == "" {
		issues = append(issues, model.Issue{Code: "L50", Path: "verifiedBy", Message: "請填寫核對人"})
	}
	if in.Evidence == "" {
		issues = append(issues, model.Issue{Code: "L50", Path: "evidence", Message: "請填寫核對依據"})
	}
	at, err := time.Parse(time.RFC3339, in.VerifiedAt)
	if err != nil {
		issues = append(issues, model.Issue{Code: "L50", Path: "verifiedAt", Message: "請提供含時區的核對時間"})
	}
	diff, err := changes(ctx, tx, st, in.Items)
	if err != nil {
		return ActivationResult{}, err
	}
	if in.DryRun {
		return ActivationResult{Issues: issues, Changes: diff}, nil
	}
	if blockingIssues(issues) {
		return ActivationResult{}, &LifecycleError{Issues: issues, Changes: diff}
	}
	model.ApplyActivation(st.doc, in.Items, model.Verification{By: in.VerifiedBy, At: in.VerifiedAt, Evidence: in.Evidence})
	body, version, err := prepare(st.customer, st.code, st.doc)
	if err != nil {
		return ActivationResult{}, err
	}
	revID, revNo, err := insertRevision(ctx, tx, st, "live", live, nil, version, body, in.Items, userID)
	if err != nil {
		return ActivationResult{}, err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO activations (revision_id, previous_revision_id, verified_by, verified_at, evidence)
VALUES ($1, $2, $3, $4, $5)`, revID, live, in.VerifiedBy, at, in.Evidence); err != nil {
		return ActivationResult{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE machines SET live_revision_id = $2 WHERE id = $1`, st.machineID, revID); err != nil {
		return ActivationResult{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE drafts SET closed_at = now() WHERE id = $1`, draftID); err != nil {
		return ActivationResult{}, err
	}
	if err := audit(ctx, tx, userID, st.machineID, "activate", map[string]any{
		"draftId": draftID, "revisionNo": revNo, "items": in.Items, "previousRevisionId": live,
	}); err != nil {
		return ActivationResult{}, err
	}
	rev, err := scanRevision(tx.QueryRow(ctx, revisionColumns+` WHERE r.id = $1`, revID))
	if err != nil {
		return ActivationResult{}, err
	}
	m, err := scanMachine(tx.QueryRow(ctx, machineColumns+` WHERE m.id = $1`, st.machineID))
	if err != nil {
		return ActivationResult{}, err
	}
	m.Role = role
	if err := tx.Commit(ctx); err != nil {
		return ActivationResult{}, err
	}
	return ActivationResult{Issues: issues, Changes: diff, Revision: &rev, Machine: &m}, nil
}
