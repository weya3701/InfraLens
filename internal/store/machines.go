package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type Machine struct {
	ID             string     `json:"id"`
	Customer       string     `json:"customer"`
	Code           string     `json:"code"`
	LiveRevisionID *string    `json:"liveRevisionId"`
	LiveRevisionNo *int       `json:"liveRevisionNo"`
	OpenDrafts     int        `json:"openDrafts"`
	ArchivedAt     *time.Time `json:"archivedAt,omitempty"`
	// Role is the signed-in user's role on this machine's customer.
	Role string `json:"role"`
}

type DraftInfo struct {
	ID             string    `json:"id"`
	MachineID      string    `json:"machineId"`
	Title          string    `json:"title"`
	BaseRevisionID *string   `json:"baseRevisionId"`
	SaveNo         int       `json:"saveNo"`
	CreatedBy      string    `json:"createdBy"`
	CreatedAt      time.Time `json:"createdAt"`
	SavedBy        string    `json:"savedBy"`
	SavedAt        time.Time `json:"savedAt"`
}

const machineColumns = `
SELECT m.id, c.name, m.code, m.live_revision_id, r.revision_no,
       (SELECT count(*) FROM drafts d WHERE d.machine_id = m.id AND d.closed_at IS NULL)::int,
       m.archived_at
FROM machines m
JOIN customers c ON c.id = m.customer_id
LEFT JOIN revisions r ON r.id = m.live_revision_id`

func scanMachine(row pgx.Row, extra ...any) (Machine, error) {
	var m Machine
	err := row.Scan(append([]any{&m.ID, &m.Customer, &m.Code, &m.LiveRevisionID, &m.LiveRevisionNo, &m.OpenDrafts, &m.ArchivedAt}, extra...)...)
	return m, err
}

// ListMachines lists the machines of customers the actor is a member of
// (every machine for admins).
func (s *Store) ListMachines(ctx context.Context, actor Actor) ([]Machine, error) {
	query := strings.Replace(machineColumns, "\nFROM machines m", ", ms.role\nFROM machines m", 1) + `
LEFT JOIN memberships ms ON ms.customer_id = m.customer_id AND ms.user_id = $1
WHERE m.archived_at IS NULL AND ($2 OR ms.role IS NOT NULL)
ORDER BY c.name, m.code`
	rows, err := s.pool.Query(ctx, query, actor.ID, actor.Admin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Machine{}
	for rows.Next() {
		var role *string
		m, err := scanMachine(rows, &role)
		if err != nil {
			return nil, err
		}
		if actor.Admin {
			m.Role = RoleAdmin
		} else if role != nil {
			m.Role = *role
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MachineDetail is a machine with its open drafts and revision history.
type MachineDetail struct {
	Machine   Machine     `json:"machine"`
	Drafts    []DraftInfo `json:"drafts"`
	Revisions []Revision  `json:"revisions"`
}

func (s *Store) GetMachine(ctx context.Context, actor Actor, id string) (MachineDetail, error) {
	role, err := roleFor(ctx, s.pool, actor, id)
	if err != nil {
		return MachineDetail{}, err
	}
	m, err := scanMachine(s.pool.QueryRow(ctx, machineColumns+` WHERE m.id = $1`, id))
	if err != nil {
		return MachineDetail{}, notFound(err)
	}
	m.Role = role
	rows, err := s.pool.Query(ctx, draftInfoColumns+` WHERE d.machine_id = $1 AND d.closed_at IS NULL ORDER BY d.created_at`, id)
	if err != nil {
		return MachineDetail{}, err
	}
	defer rows.Close()
	drafts := []DraftInfo{}
	for rows.Next() {
		var d DraftInfo
		if err := scanDraftInfo(rows, &d); err != nil {
			return MachineDetail{}, err
		}
		drafts = append(drafts, d)
	}
	if err := rows.Err(); err != nil {
		return MachineDetail{}, err
	}
	revisions, err := listRevisions(ctx, s.pool, id)
	if err != nil {
		return MachineDetail{}, err
	}
	return MachineDetail{Machine: m, Drafts: drafts, Revisions: revisions}, nil
}

// CreateMachine registers a machine without content, creating its customer
// when needed. Only admins manage customers and machines.
func (s *Store) CreateMachine(ctx context.Context, actor Actor, customer, code string) (Machine, error) {
	m, _, err := s.RegisterMachine(ctx, actor, customer, code, "", nil)
	return m, err
}

// RegisterMachine registers a machine and, when doc is given, its first draft
// in the same transaction, so a machine never exists without the content it
// was registered with. Only admins manage customers and machines.
func (s *Store) RegisterMachine(ctx context.Context, actor Actor, customer, code, title string, doc []byte) (Machine, *Draft, error) {
	m, draftID, err := s.registerMachine(ctx, actor, customer, code, title, doc)
	if err != nil || draftID == "" {
		return m, nil, err
	}
	d, err := s.GetDraft(ctx, actor, draftID)
	if err != nil {
		return Machine{}, nil, err
	}
	m.OpenDrafts = 1
	return m, &d, nil
}

func (s *Store) registerMachine(ctx context.Context, actor Actor, customer, code, title string, doc []byte) (Machine, string, error) {
	if err := requireAdmin(&actor); err != nil {
		return Machine{}, "", err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Machine{}, "", err
	}
	defer tx.Rollback(ctx)
	var customerID, machineID string
	// The no-op update makes RETURNING yield the id of an existing customer.
	err = tx.QueryRow(ctx, `
INSERT INTO customers (name) VALUES ($1)
ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name
RETURNING id`, customer).Scan(&customerID)
	if err != nil {
		return Machine{}, "", err
	}
	err = tx.QueryRow(ctx, `INSERT INTO machines (customer_id, code) VALUES ($1, $2) RETURNING id`, customerID, code).Scan(&machineID)
	if isUniqueViolation(err) {
		return Machine{}, "", ErrExists
	} else if err != nil {
		return Machine{}, "", err
	}
	if err := audit(ctx, tx, actor.ID, machineID, "machine.create", map[string]any{"customer": customer, "code": code}); err != nil {
		return Machine{}, "", err
	}
	draftID := ""
	if doc != nil {
		if draftID, err = insertDraft(ctx, tx, actor.ID, machineID, customer, code, nil, title, doc); err != nil {
			return Machine{}, "", err
		}
	}
	m, err := scanMachine(tx.QueryRow(ctx, machineColumns+` WHERE m.id = $1`, machineID))
	if err != nil {
		return Machine{}, "", err
	}
	m.Role = RoleAdmin
	return m, draftID, tx.Commit(ctx)
}
