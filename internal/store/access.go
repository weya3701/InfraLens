package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Actor is the signed-in user an operation runs as. It always comes from a
// session lookup (or, for bootstrap tools, from the database directly).
type Actor struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Admin       bool   `json:"admin"`
}

// Roles per customer, from the design document. Admins have every right.
const (
	RoleViewer   = "viewer"   // 檢視與匯出
	RoleEditor   = "editor"   // 編輯草稿、匯入
	RoleApprover = "approver" // 下單凍版、上線
	RoleAdmin    = "admin"    // 系統管理員：管理客戶、機台名稱與成員
)

var roleRank = map[string]int{RoleViewer: 1, RoleEditor: 2, RoleApprover: 3, RoleAdmin: 4}

// ErrForbidden means the user can see the machine but lacks the role.
// Machines of customers the user is not a member of answer ErrNotFound, so
// their existence is not revealed.
var ErrForbidden = errors.New("權限不足")

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// roleFor returns the actor's role on a machine's customer. Deleted
// (archived) machines answer ErrNotFound.
func roleFor(ctx context.Context, q querier, a Actor, machineID string) (string, error) {
	var role *string
	err := q.QueryRow(ctx, `
SELECT ms.role FROM machines m
LEFT JOIN memberships ms ON ms.customer_id = m.customer_id AND ms.user_id = $2
WHERE m.id = $1 AND m.archived_at IS NULL`, machineID, a.ID).Scan(&role)
	if err != nil {
		return "", notFound(err)
	}
	if a.Admin {
		return RoleAdmin, nil
	}
	if role == nil {
		return "", ErrNotFound
	}
	return *role, nil
}

// require checks that the actor has at least the given role on the machine.
func require(ctx context.Context, q querier, a Actor, machineID, need string) (string, error) {
	role, err := roleFor(ctx, q, a, machineID)
	if err != nil {
		return "", err
	}
	if roleRank[role] < roleRank[need] {
		return role, ErrForbidden
	}
	return role, nil
}

func draftMachine(ctx context.Context, q querier, draftID string) (string, error) {
	var id string
	err := q.QueryRow(ctx, `SELECT machine_id FROM drafts WHERE id = $1`, draftID).Scan(&id)
	return id, notFound(err)
}

func requireDraft(ctx context.Context, q querier, a Actor, draftID, need string) (string, error) {
	machineID, err := draftMachine(ctx, q, draftID)
	if err != nil {
		return "", err
	}
	return require(ctx, q, a, machineID, need)
}

func requireAdmin(a *Actor) error {
	if a != nil && !a.Admin {
		return ErrForbidden
	}
	return nil
}
