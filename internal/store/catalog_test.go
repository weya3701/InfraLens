package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/weya3701/InfraLens/internal/model"
)

func catalogIDs(t *testing.T, s *Store, a Actor) map[string]model.Row {
	t.Helper()
	c, err := s.GetCatalog(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]model.Row{}
	for _, r := range append(c.Repositories, c.Artifacts...) {
		out[model.Str(r, "id")] = r
	}
	return out
}

func docOf(t *testing.T, raw json.RawMessage) model.Document {
	t.Helper()
	d, err := decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func labelOf(d model.Document, id string) model.Row {
	for _, r := range rowsOf(d, "resourceLabels") {
		if model.Str(r, "id") == id {
			return r
		}
	}
	return nil
}

func TestCatalog(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	admin, _ := testActor(s, "Admin", true)
	editor, _ := testActor(s, "Editor", false)

	// 匯入：文件內的儲存庫與資源併入中央目錄，再次匯入相同內容不會重複
	m, d, err := s.RegisterMachine(ctx, admin, unique("目錄-"), "M01", "首次建置", planJSON(t))
	if err != nil {
		t.Fatal(err)
	}
	before := catalogIDs(t, s, admin)
	for _, id := range []string{"reg", "models", "aPg", "aInfer", "aDetect"} {
		if before[id] == nil {
			t.Fatalf("匯入後目錄應有 %s", id)
		}
	}
	if _, _, err := s.RegisterMachine(ctx, admin, unique("目錄-"), "M01", "首次建置", sampleJSON(t)); err != nil {
		t.Fatal(err)
	}
	if after := catalogIDs(t, s, admin); len(after) != len(before) {
		t.Fatalf("相同內容不應重複匯入：%d → %d", len(before), len(after))
	}

	// 4.3 舊檔：同 ID 不同內容視為另一項資源，標籤改指向新 ID
	var legacy model.Document
	json.Unmarshal(sampleJSON(t), &legacy)
	for _, x := range legacy["artifacts"].([]any) {
		if a := x.(map[string]any); a["id"] == "aPg" {
			a["version"], a["tag"] = "99", "99"
			a["resourceLabelIds"] = []any{"postgresImage"}
		}
	}
	for _, x := range legacy["resourceLabels"].([]any) {
		l := x.(map[string]any)
		delete(l, "artifactIds")
		l["deviceId"] = "h"
	}
	for _, x := range legacy["devices"].([]any) {
		delete(x.(map[string]any), "resourceLabelIds")
	}
	legacy["schemaVersion"] = "4.3"
	raw, _ := json.Marshal(legacy)
	_, old, err := s.RegisterMachine(ctx, admin, unique("舊檔-"), "M01", "首次建置", raw)
	if err != nil {
		t.Fatal(err)
	}
	pg := labelOf(docOf(t, old.Document), "postgresImage")
	refs, _ := pg["artifactIds"].([]any)
	if len(refs) != 1 || refs[0] == "aPg" {
		t.Fatalf("內容不同的舊資源應另立 ID：%v", refs)
	}
	if v := model.Str(catalogIDs(t, s, admin)[refs[0].(string)], "version"); v != "99" {
		t.Fatalf("新資源內容：%q", v)
	}

	// 維護權限與驗證
	id := unique("model-")
	item := func(version string) []byte {
		b, _ := json.Marshal(model.Row{"type": "model", "repositoryId": "models", "path": "x/" + id + ".onnx", "version": version, "target": "/models/" + id + ".onnx"})
		return b
	}
	if _, err := s.PutCatalogItem(ctx, editor, "artifacts", id, item("1")); !errors.Is(err, ErrForbidden) {
		t.Fatalf("非管理員不得修改目錄：%v", err)
	}
	if _, err := s.PutCatalogItem(ctx, admin, "artifacts", id, []byte(`{"type":"model","repositoryId":"nope","path":"a","version":"1"}`)); !errors.As(err, new(*ValidationError)) {
		t.Fatalf("不存在的儲存庫應驗證失敗：%v", err)
	}
	if _, err := s.PutCatalogItem(ctx, admin, "repositories", "aPg", []byte(`{"type":"http","base":"https://x.example"}`)); !errors.Is(err, ErrExists) {
		t.Fatalf("ID 須在儲存庫與資源間唯一：%v", err)
	}
	if _, err := s.PutCatalogItem(ctx, admin, "artifacts", id, item("1")); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCatalogItem(ctx, admin, "repositories", "models"); !errors.Is(err, ErrInUse) {
		t.Fatalf("使用中的儲存庫不得刪除：%v", err)
	}

	// 草稿跟著目錄最新內容，凍結的版本保留快照
	grant(t, s, admin, m.ID, editor, RoleApprover)
	doc := docOf(t, d.Document)
	labelOf(doc, "ocrModel")["artifactIds"] = []any{"aOCR", id}
	b, _ := json.Marshal(doc)
	saved, err := s.SaveDraft(ctx, editor, d.ID, d.SaveNo, b)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(rowsOf(docOf(t, saved.Document), "artifacts"), func(r model.Row) bool { return model.Str(r, "id") == id }) {
		t.Fatal("加入標籤的資源應帶入快照")
	}
	if _, err := s.PutCatalogItem(ctx, admin, "artifacts", id, item("2")); err != nil {
		t.Fatal(err)
	}
	version := func(raw json.RawMessage) string {
		for _, r := range rowsOf(docOf(t, raw), "artifacts") {
			if model.Str(r, "id") == id {
				return model.Str(r, "version")
			}
		}
		return ""
	}
	cur, _ := s.GetDraft(ctx, editor, d.ID)
	if version(cur.Document) != "2" {
		t.Fatalf("草稿應帶入目錄最新版本：%q", version(cur.Document))
	}
	ordered, err := s.Order(ctx, editor, d.ID, cur.SaveNo, "PO-1", []string{"r1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutCatalogItem(ctx, admin, "artifacts", id, item("3")); err != nil {
		t.Fatal(err)
	}
	rev, err := s.GetRevision(ctx, editor, ordered.Revision.ID)
	if err != nil {
		t.Fatal(err)
	}
	if version(rev.Document) != "2" {
		t.Fatalf("凍結版本不應隨目錄變動：%q", version(rev.Document))
	}

	// 刪除目錄資源：草稿標籤移除該資源，標籤與軟體需求保留
	if err := s.DeleteCatalogItem(ctx, admin, "artifacts", id); err != nil {
		t.Fatal(err)
	}
	cur, _ = s.GetDraft(ctx, editor, d.ID)
	after := docOf(t, cur.Document)
	if l := labelOf(after, "ocrModel"); l == nil || slices.Contains(l["artifactIds"].([]any), any(id)) || version(cur.Document) != "" {
		t.Fatalf("刪除後草稿不應再引用：%v", l)
	}
	if rev, _ := s.GetRevision(ctx, editor, ordered.Revision.ID); version(rev.Document) != "2" {
		t.Fatal("刪除目錄資源不影響凍結版本")
	}
}
