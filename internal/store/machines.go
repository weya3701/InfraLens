package store

import (
	"context"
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

func scanMachine(row pgx.Row) (Machine, error) {
	var m Machine
	err := row.Scan(&m.ID, &m.Customer, &m.Code, &m.LiveRevisionID, &m.LiveRevisionNo, &m.OpenDrafts, &m.ArchivedAt)
	return m, err
}

func (s *Store) ListMachines(ctx context.Context) ([]Machine, error) {
	rows, err := s.pool.Query(ctx, machineColumns+` WHERE m.archived_at IS NULL ORDER BY c.name, m.code`)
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

// MachineDetail is a machine with its open drafts and revision history.
type MachineDetail struct {
	Machine   Machine     `json:"machine"`
	Drafts    []DraftInfo `json:"drafts"`
	Revisions []Revision  `json:"revisions"`
}

func (s *Store) GetMachine(ctx context.Context, id string) (MachineDetail, error) {
	m, err := scanMachine(s.pool.QueryRow(ctx, machineColumns+` WHERE m.id = $1`, id))
	if err != nil {
		return MachineDetail{}, notFound(err)
	}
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

// CreateMachine registers a machine, creating its customer when needed.
func (s *Store) CreateMachine(ctx context.Context, userID, customer, code string) (Machine, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Machine{}, err
	}
	defer tx.Rollback(ctx)
	var customerID, machineID string
	// The no-op update makes RETURNING yield the id of an existing customer.
	err = tx.QueryRow(ctx, `
INSERT INTO customers (name) VALUES ($1)
ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name
RETURNING id`, customer).Scan(&customerID)
	if err != nil {
		return Machine{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO machines (customer_id, code) VALUES ($1, $2) RETURNING id`, customerID, code).Scan(&machineID)
	if isUniqueViolation(err) {
		return Machine{}, ErrExists
	} else if err != nil {
		return Machine{}, err
	}
	if err := audit(ctx, tx, userID, machineID, "machine.create", map[string]any{"customer": customer, "code": code}); err != nil {
		return Machine{}, err
	}
	m, err := scanMachine(tx.QueryRow(ctx, machineColumns+` WHERE m.id = $1`, machineID))
	if err != nil {
		return Machine{}, err
	}
	return m, tx.Commit(ctx)
}
