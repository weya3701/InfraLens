package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/weya3701/InfraLens/internal/model"
)

func TestDeviceKinds(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	admin, _ := testActor(s, "Admin", true)
	editor, _ := testActor(s, "Editor", false)
	id := unique("storage-")

	if _, err := s.PutDeviceKind(ctx, editor, DeviceKind{ID: id, Name: "儲存設備", Base: "server"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("非管理員不得新增：%v", err)
	}
	for _, bad := range []DeviceKind{{ID: "server", Name: "x", Base: "server"}, {ID: "equipment", Name: "x", Base: "server"}, {ID: id, Name: " ", Base: "server"}, {ID: id, Name: "x", Base: "router"}} {
		if _, err := s.PutDeviceKind(ctx, admin, bad); !errors.As(err, new(*InputError)) {
			t.Fatalf("應拒絕 %+v：%v", bad, err)
		}
	}
	if _, err := s.PutDeviceKind(ctx, admin, DeviceKind{ID: id, Name: "儲存設備", Base: "server"}); err != nil {
		t.Fatal(err)
	}
	robot := unique("robot-")
	if _, err := s.PutDeviceKind(ctx, admin, DeviceKind{ID: robot, Name: "機械手臂", Base: "equipment"}); err != nil {
		t.Fatalf("應可以「設備」為基礎類型：%v", err)
	}
	if err := s.DeleteDeviceKind(ctx, admin, robot); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListDeviceKinds(ctx, editor)
	found := false
	for _, k := range list {
		found = found || k.ID == id
	}
	if !found {
		t.Fatal("新類別應出現在清單")
	}

	// 草稿使用自訂類別：儲存時帶入定義快照，之後跟著最新定義
	m, d, err := s.RegisterMachine(ctx, admin, unique("類別-"), "M01", "首次建置", planJSON(t))
	if err != nil {
		t.Fatal(err)
	}
	grant(t, s, admin, m.ID, editor, RoleApprover)
	doc := docOf(t, d.Document)
	for _, dev := range rowsOf(doc, "devices") {
		if model.Str(dev, "id") == "sw" {
			dev["kind"] = id
		}
	}
	b, _ := json.Marshal(doc)
	saved, err := s.SaveDraft(ctx, editor, d.ID, d.SaveNo, b)
	if err != nil {
		t.Fatal(err)
	}
	name := func(raw json.RawMessage) string {
		kinds, _ := docOf(t, raw)["deviceKinds"].([]any)
		for _, x := range kinds {
			if r := x.(model.Row); model.Str(r, "id") == id {
				return model.Str(r, "name")
			}
		}
		return ""
	}
	if name(saved.Document) != "儲存設備" {
		t.Fatalf("儲存後應帶入類別快照：%s", saved.Document)
	}
	if _, err := s.PutDeviceKind(ctx, admin, DeviceKind{ID: id, Name: "儲存陣列", Base: "server"}); err != nil {
		t.Fatal(err)
	}
	cur, _ := s.GetDraft(ctx, editor, d.ID)
	if name(cur.Document) != "儲存陣列" {
		t.Fatal("草稿應帶入最新定義")
	}
	ordered, err := s.Order(ctx, editor, d.ID, cur.SaveNo, "PO-1", []string{"r1"}, false)
	if err != nil {
		t.Fatal(err)
	}

	// 刪除後：草稿與凍結版本保留快照，照樣能開啟與儲存
	if err := s.DeleteDeviceKind(ctx, editor, id); !errors.Is(err, ErrForbidden) {
		t.Fatalf("非管理員不得刪除：%v", err)
	}
	if err := s.DeleteDeviceKind(ctx, admin, id); err != nil {
		t.Fatal(err)
	}
	cur, err = s.GetDraft(ctx, editor, d.ID)
	if err != nil || name(cur.Document) != "儲存陣列" {
		t.Fatalf("刪除後草稿應保留快照：%v", err)
	}
	if _, err := s.SaveDraft(ctx, editor, d.ID, cur.SaveNo, cur.Document); err != nil {
		t.Fatalf("刪除後草稿仍應可儲存：%v", err)
	}
	if rev, _ := s.GetRevision(ctx, editor, ordered.Revision.ID); name(rev.Document) != "儲存陣列" {
		t.Fatal("凍結版本應保留快照")
	}
	if err := s.DeleteDeviceKind(ctx, admin, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("重複刪除：%v", err)
	}
}
