package store

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/weya3701/InfraLens/internal/model"
)

// DeviceKind is an admin-defined device kind. It behaves like its base kind.
type DeviceKind struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Base string `json:"base"`
}

func (k DeviceKind) row() model.Row {
	return model.Row{"id": k.ID, "name": k.Name, "base": k.Base}
}

func listKinds(ctx context.Context, q dbtx, ids []string) (map[string]DeviceKind, error) {
	query, args := `SELECT id, name, base FROM device_kinds`, []any{}
	if ids != nil {
		query, args = query+` WHERE id = ANY($1)`, []any{ids}
	}
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]DeviceKind{}
	for rows.Next() {
		var k DeviceKind
		if err := rows.Scan(&k.ID, &k.Name, &k.Base); err != nil {
			return nil, err
		}
		out[k.ID] = k
	}
	return out, rows.Err()
}

// ListDeviceKinds returns the custom kinds ordered by ID. Every signed-in
// user may read them, since editors choose them for devices.
func (s *Store) ListDeviceKinds(ctx context.Context, actor Actor) ([]DeviceKind, error) {
	kinds, err := listKinds(ctx, s.pool, nil)
	if err != nil {
		return nil, err
	}
	out := make([]DeviceKind, 0, len(kinds))
	for _, k := range kinds {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// PutDeviceKind creates or replaces a custom kind. Built-in kinds cannot be
// redefined. Drafts pick up a changed name or base the next time they are
// read; frozen revisions keep their snapshot. Only admins.
func (s *Store) PutDeviceKind(ctx context.Context, actor Actor, k DeviceKind) (DeviceKind, error) {
	if err := requireAdmin(&actor); err != nil {
		return DeviceKind{}, err
	}
	k.Name = strings.TrimSpace(k.Name)
	if !model.ValidID(k.ID) || slices.Contains(model.BuiltinKinds, k.ID) {
		return DeviceKind{}, &InputError{"識別碼須為英數代號（可用 . - _），且不可與內建類別 server、switch、firewall、equipment 相同"}
	}
	if k.Name == "" || len([]rune(k.Name)) > 100 {
		return DeviceKind{}, &InputError{"請填寫 100 字以內的顯示名稱"}
	}
	if !slices.Contains(model.BuiltinKinds, k.Base) {
		return DeviceKind{}, &InputError{"基礎類型須為 server、switch、firewall 或 equipment"}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return DeviceKind{}, err
	}
	defer tx.Rollback(ctx)
	var created bool
	if err := tx.QueryRow(ctx, `
INSERT INTO device_kinds (id, name, base, updated_by) VALUES ($1, $2, $3, $4)
ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, base = EXCLUDED.base, updated_by = EXCLUDED.updated_by, updated_at = now()
RETURNING xmax = 0`, k.ID, k.Name, k.Base, actor.ID).Scan(&created); err != nil {
		return DeviceKind{}, err
	}
	action := "kind.update"
	if created {
		action = "kind.create"
	}
	if err := auditAdmin(ctx, tx, &actor, action, map[string]any{"id": k.ID, "name": k.Name, "base": k.Base}); err != nil {
		return DeviceKind{}, err
	}
	return k, tx.Commit(ctx)
}

// DeleteDeviceKind removes a custom kind. It can no longer be chosen; drafts
// and revisions that use it keep the definition in their snapshot. Only admins.
func (s *Store) DeleteDeviceKind(ctx context.Context, actor Actor, id string) error {
	if err := requireAdmin(&actor); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM device_kinds WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := auditAdmin(ctx, tx, &actor, "kind.delete", map[string]any{"id": id}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// resolveKinds rewrites the document's deviceKinds snapshot to the custom
// kinds its devices use: the current definition when the kind still exists,
// else the definition the document already carried. Unused kinds are dropped.
func resolveKinds(ctx context.Context, q dbtx, d model.Document) error {
	used := []string{}
	for _, dev := range rowsOf(d, "devices") {
		k := model.Str(dev, "kind")
		if k != "" && !slices.Contains(model.BuiltinKinds, k) && !slices.Contains(used, k) {
			used = append(used, k)
		}
	}
	carried := map[string]model.Row{}
	if a, ok := d["deviceKinds"].([]any); ok {
		for _, x := range a {
			if r, ok := x.(model.Row); ok {
				carried[model.Str(r, "id")] = r
			}
		}
	} else if _, present := d["deviceKinds"]; present {
		return nil // Leave malformed input for the validator.
	}
	current, err := listKinds(ctx, q, used)
	if err != nil {
		return err
	}
	sort.Strings(used)
	out := []any{}
	for _, id := range used {
		if k, ok := current[id]; ok {
			out = append(out, k.row())
		} else if r := carried[id]; r != nil {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		delete(d, "deviceKinds")
	} else {
		d["deviceKinds"] = out
	}
	return nil
}
