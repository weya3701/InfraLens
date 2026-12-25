package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/weya3701/InfraLens/internal/model"
)

// The central resource catalog holds every repository and deployment resource
// (artifact), shared by all customers and maintained by admins. A machine
// document only keeps deployment labels that list catalog artifact IDs; its
// repositories and artifacts collections are a snapshot that resolve fills
// from the catalog whenever a draft is read or written. Order freezes and
// activations store that snapshot, so later catalog edits never change a
// frozen revision.

// ErrInUse rejects deleting a repository that artifacts still use.
var ErrInUse = errors.New("仍有部署資源使用此儲存庫，請先刪除或改用其他儲存庫")

type dbtx interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Catalog is the whole central catalog with each artifact's resolved source.
type Catalog struct {
	Repositories []model.Row       `json:"repositories"`
	Artifacts    []model.Row       `json:"artifacts"`
	Sources      map[string]string `json:"sources"`
}

func decodeRow(raw []byte) (model.Row, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var r model.Row
	if dec.Decode(&r) != nil || r == nil || dec.Decode(new(any)) != io.EOF {
		return nil, invalid("資源格式錯誤")
	}
	return r, nil
}

// catalogRows loads catalog entries of one kind, optionally limited to ids,
// ordered by ID.
func catalogRows(ctx context.Context, q dbtx, kind string, ids []string) ([]model.Row, error) {
	query := `SELECT data FROM catalog_items WHERE kind = $1`
	args := []any{kind}
	if ids != nil {
		query += ` AND id = ANY($2)`
		args = append(args, ids)
	}
	rows, err := q.Query(ctx, query+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Row{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		r, err := decodeRow(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func loadCatalog(ctx context.Context, q dbtx) (Catalog, error) {
	repos, err := catalogRows(ctx, q, "repositories", nil)
	if err != nil {
		return Catalog{}, err
	}
	arts, err := catalogRows(ctx, q, "artifacts", nil)
	if err != nil {
		return Catalog{}, err
	}
	return Catalog{Repositories: repos, Artifacts: arts, Sources: model.CheckCatalog(repos, arts).Sources}, nil
}

// GetCatalog returns the catalog. Every signed-in user may read it, since
// editors add its resources to their machines' deployment labels.
func (s *Store) GetCatalog(ctx context.Context, actor Actor) (Catalog, error) {
	return loadCatalog(ctx, s.pool)
}

// lockCatalog serializes catalog writes (edits and imports) so ID choices and
// reference checks see a stable catalog. Readers are not blocked.
func lockCatalog(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `LOCK TABLE catalog_items IN SHARE ROW EXCLUSIVE MODE`)
	return err
}

func upsertItem(ctx context.Context, tx pgx.Tx, userID, kind string, r model.Row) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO catalog_items (id, kind, data, updated_by) VALUES ($1, $2, $3::jsonb, $4)
ON CONFLICT (id) DO UPDATE SET data = EXCLUDED.data, updated_by = EXCLUDED.updated_by, updated_at = now()`,
		model.Str(r, "id"), kind, string(data), userID)
	return err
}

func validKind(kind string) bool { return slices.Contains(model.CatalogGroups, kind) }

// PutCatalogItem creates or replaces one repository or artifact. The whole
// catalog is validated with the document rules, so an artifact must name an
// existing repository and IDs stay unique across both kinds. Only admins.
func (s *Store) PutCatalogItem(ctx context.Context, actor Actor, kind, id string, raw []byte) (model.Row, error) {
	if err := requireAdmin(&actor); err != nil {
		return nil, err
	}
	if !validKind(kind) || !model.ValidID(id) {
		return nil, ErrNotFound
	}
	r, err := decodeRow(raw)
	if err != nil {
		return nil, err
	}
	r["id"] = id
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := lockCatalog(ctx, tx); err != nil {
		return nil, err
	}
	var existing string
	err = tx.QueryRow(ctx, `SELECT kind FROM catalog_items WHERE id = $1`, id).Scan(&existing)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if existing != "" && existing != kind {
		return nil, ErrExists
	}
	cat, err := loadCatalog(ctx, tx)
	if err != nil {
		return nil, err
	}
	replace := func(rows []model.Row) []model.Row {
		out := slices.DeleteFunc(slices.Clone(rows), func(x model.Row) bool { return model.Str(x, "id") == id })
		return append(out, r)
	}
	repos, arts := cat.Repositories, cat.Artifacts
	if kind == "repositories" {
		repos = replace(repos)
	} else {
		arts = replace(arts)
	}
	if report := model.CheckCatalog(repos, arts); report.Invalid() {
		return nil, &ValidationError{Report: report}
	}
	if err := upsertItem(ctx, tx, actor.ID, kind, r); err != nil {
		return nil, err
	}
	action := "catalog.update"
	if existing == "" {
		action = "catalog.create"
	}
	if err := auditAdmin(ctx, tx, &actor, action, map[string]any{"kind": kind, "id": id}); err != nil {
		return nil, err
	}
	return r, tx.Commit(ctx)
}

// DeleteCatalogItem removes a repository or artifact. Drafts whose labels
// list a deleted artifact lose it the next time they are read; the labels and
// the installations' requirements stay, as when a resource was deleted from a
// document. Frozen revisions keep their snapshot. Only admins.
func (s *Store) DeleteCatalogItem(ctx context.Context, actor Actor, kind, id string) error {
	if err := requireAdmin(&actor); err != nil {
		return err
	}
	if !validKind(kind) || !model.ValidID(id) {
		return ErrNotFound
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockCatalog(ctx, tx); err != nil {
		return err
	}
	if kind == "repositories" {
		var users int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM catalog_items WHERE kind = 'artifacts' AND data->>'repositoryId' = $1`, id).Scan(&users); err != nil {
			return err
		}
		if users > 0 {
			return ErrInUse
		}
	}
	tag, err := tx.Exec(ctx, `DELETE FROM catalog_items WHERE id = $1 AND kind = $2`, id, kind)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := auditAdmin(ctx, tx, &actor, "catalog.delete", map[string]any{"kind": kind, "id": id}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func rowsOf(d model.Document, g string) []model.Row {
	out := []model.Row{}
	a, _ := d[g].([]any)
	for _, x := range a {
		if r, ok := x.(model.Row); ok {
			out = append(out, r)
		}
	}
	return out
}

// content is a row without its ID, for recognizing the same resource under
// another ID. Go encodes map keys sorted, so equal content encodes equally.
func content(r model.Row) string {
	c := model.Row{}
	for k, v := range r {
		if k != "id" {
			c[k] = v
		}
	}
	b, _ := json.Marshal(c)
	return string(b)
}

// importResources merges a document's embedded repositories and artifacts
// into the catalog and points its labels at the catalog IDs. A resource maps
// to a catalog entry with the same ID and content, else (for a 4.4 document,
// whose IDs already are catalog IDs) to the entry with the same ID, else to
// any entry with the same content; otherwise it is added, keeping its ID
// when free. A pre-4.4 document's IDs were local to the file, so same ID with
// different content becomes a separate entry there.
func importResources(ctx context.Context, tx pgx.Tx, userID string, d model.Document, legacy bool) error {
	repos, arts := rowsOf(d, "repositories"), rowsOf(d, "artifacts")
	if len(repos) == 0 && len(arts) == 0 {
		return nil
	}
	if err := lockCatalog(ctx, tx); err != nil {
		return err
	}
	cat, err := loadCatalog(ctx, tx)
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	for _, g := range model.Groups {
		if !validKind(g) {
			for _, r := range rowsOf(d, g) {
				taken[model.Str(r, "id")] = true
			}
		}
	}
	byID := map[string]model.Row{}
	kindOf := map[string]string{}
	byContent := map[string]string{}
	for kind, rows := range map[string][]model.Row{"repositories": cat.Repositories, "artifacts": cat.Artifacts} {
		for _, r := range rows {
			id := model.Str(r, "id")
			byID[id], kindOf[id], taken[id] = r, kind, true
			byContent[kind+content(r)] = id
		}
	}
	free := func(id string) string {
		if !model.ValidID(id) {
			id = "resource"
		}
		out := id
		for n := 2; taken[out]; n++ {
			out = fmt.Sprintf("%.90s-%d", id, n)
		}
		taken[out] = true
		return out
	}
	added := map[string][]model.Row{}
	resolve := func(kind string, r model.Row) string {
		id := model.Str(r, "id")
		if kindOf[id] == kind && (content(byID[id]) == content(r) || !legacy) {
			return id
		}
		if same := byContent[kind+content(r)]; same != "" {
			return same
		}
		next := model.Row{}
		for k, v := range r {
			next[k] = v
		}
		next["id"] = free(id)
		added[kind] = append(added[kind], next)
		byContent[kind+content(next)] = model.Str(next, "id")
		return model.Str(next, "id")
	}
	repoMap := map[string]string{}
	for _, r := range repos {
		repoMap[model.Str(r, "id")] = resolve("repositories", r)
	}
	artMap := map[string]string{}
	for _, a := range arts {
		mapped := model.Row{}
		for k, v := range a {
			mapped[k] = v
		}
		if to, ok := repoMap[model.Str(a, "repositoryId")]; ok {
			mapped["repositoryId"] = to
		}
		artMap[model.Str(a, "id")] = resolve("artifacts", mapped)
	}
	if len(added["repositories"])+len(added["artifacts"]) > 0 {
		if report := model.CheckCatalog(append(cat.Repositories, added["repositories"]...), append(cat.Artifacts, added["artifacts"]...)); report.Invalid() {
			return &ValidationError{Report: report}
		}
		created := []string{}
		for _, kind := range model.CatalogGroups {
			for _, r := range added[kind] {
				if err := upsertItem(ctx, tx, userID, kind, r); err != nil {
					return err
				}
				created = append(created, model.Str(r, "id"))
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_log (user_id, action, detail) VALUES ($1, 'catalog.import', $2)`,
			userID, map[string]any{"created": created}); err != nil {
			return err
		}
	}
	for _, label := range rowsOf(d, "resourceLabels") {
		refs, ok := label["artifactIds"].([]any)
		if !ok {
			continue
		}
		out := []any{}
		for _, x := range refs {
			if id, ok := x.(string); ok && artMap[id] != "" {
				x = artMap[id]
			}
			if !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
		label["artifactIds"] = out
	}
	return nil
}

// resolveResources replaces the document's resource snapshot with the
// current catalog entries its labels list. Label entries missing from the
// catalog are dropped (the label and its requirements stay).
func resolveResources(ctx context.Context, q dbtx, d model.Document) error {
	wanted := []string{}
	labels := rowsOf(d, "resourceLabels")
	for _, label := range labels {
		refs, _ := label["artifactIds"].([]any)
		for _, x := range refs {
			if id, ok := x.(string); ok && !slices.Contains(wanted, id) {
				wanted = append(wanted, id)
			}
		}
	}
	arts, err := catalogRows(ctx, q, "artifacts", wanted)
	if err != nil {
		return err
	}
	found := map[string]bool{}
	repoIDs := []string{}
	for _, a := range arts {
		found[model.Str(a, "id")] = true
		if r := model.Str(a, "repositoryId"); !slices.Contains(repoIDs, r) {
			repoIDs = append(repoIDs, r)
		}
	}
	repos, err := catalogRows(ctx, q, "repositories", repoIDs)
	if err != nil {
		return err
	}
	for _, label := range labels {
		refs, ok := label["artifactIds"].([]any)
		if !ok {
			continue // Leave malformed input for the validator.
		}
		label["artifactIds"] = slices.DeleteFunc(refs, func(x any) bool {
			id, isString := x.(string)
			return isString && !found[id]
		})
	}
	toAny := func(rows []model.Row) []any {
		sort.Slice(rows, func(i, j int) bool { return model.Str(rows[i], "id") < model.Str(rows[j], "id") })
		out := make([]any, len(rows))
		for i, r := range rows {
			out[i] = r
		}
		return out
	}
	d["repositories"], d["artifacts"] = toAny(repos), toAny(arts)
	return nil
}

// syncResources refreshes a document's shared snapshots: it imports the
// embedded resources when the document predates the catalog or was imported
// by a user, resolves the resource snapshot and the custom device kinds.
func syncResources(ctx context.Context, tx pgx.Tx, userID string, d model.Document, legacy, imported bool) error {
	if legacy || imported {
		if err := importResources(ctx, tx, userID, d, legacy); err != nil {
			return err
		}
	}
	if err := resolveResources(ctx, tx, d); err != nil {
		return err
	}
	return resolveKinds(ctx, tx, d)
}
