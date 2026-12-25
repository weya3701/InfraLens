package store

import (
	"context"
	"errors"
	"testing"
)

func TestDeleteMachine(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	admin, _ := testActor(s, "Admin", true)
	approver, _ := testActor(s, "Approver", false)
	editor, _ := testActor(s, "Editor", false)
	customer := unique("刪除-")

	// 草稿階段：只有管理員能刪除；刪除後草稿關閉、清單與權限都看不到
	m, err := s.CreateMachine(ctx, admin, customer, "M01")
	if err != nil {
		t.Fatal(err)
	}
	grant(t, s, admin, m.ID, approver, RoleApprover)
	d, err := s.CreateDraft(ctx, admin, m.ID, "首次建置", planJSON(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMachine(ctx, approver, m.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("非管理員不得刪除：%v", err)
	}
	if err := s.DeleteMachine(ctx, admin, m.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMachine(ctx, admin, m.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("重複刪除應找不到：%v", err)
	}
	if _, err := s.GetMachine(ctx, admin, m.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("已刪除的機台不應可讀：%v", err)
	}
	if _, err := s.GetDraft(ctx, admin, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("已刪除機台的草稿不應可讀：%v", err)
	}
	list, _ := s.ListMachines(ctx, admin)
	for _, x := range list {
		if x.ID == m.ID {
			t.Fatal("已刪除的機台仍在清單")
		}
	}
	var open int
	s.pool.QueryRow(ctx, `SELECT count(*) FROM drafts WHERE machine_id = $1 AND closed_at IS NULL`, m.ID).Scan(&open)
	if open != 0 {
		t.Fatalf("刪除後應關閉草稿：%d", open)
	}
	var action string
	s.pool.QueryRow(ctx, `SELECT action FROM audit_log WHERE machine_id = $1 ORDER BY id DESC LIMIT 1`, m.ID).Scan(&action)
	if action != "machine.delete" {
		t.Fatalf("應記錄稽核：%q", action)
	}

	// 同一個代號可以重新登錄
	m2, err := s.CreateMachine(ctx, admin, customer, "M01")
	if err != nil {
		t.Fatalf("刪除後應可重用代號：%v", err)
	}
	if _, err := s.CreateMachine(ctx, admin, customer, "M01"); !errors.Is(err, ErrExists) {
		t.Fatalf("未刪除的代號仍須唯一：%v", err)
	}

	// 規劃中（已下單、尚未上線）也可刪除
	grant(t, s, admin, m2.ID, approver, RoleApprover)
	grant(t, s, admin, m2.ID, editor, RoleEditor)
	d, _ = s.CreateDraft(ctx, admin, m2.ID, "首次建置", planJSON(t))
	if _, err := s.Order(ctx, approver, d.ID, d.SaveNo, "PO-1", []string{"r1"}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMachine(ctx, admin, m2.ID); err != nil {
		t.Fatalf("規劃中的機台應可刪除：%v", err)
	}

	// 已上線：須先由核准者退回才能刪除
	m3, _ := s.CreateMachine(ctx, admin, customer, "M03")
	grant(t, s, admin, m3.ID, approver, RoleApprover)
	grant(t, s, admin, m3.ID, editor, RoleEditor)
	d, _ = s.CreateDraft(ctx, admin, m3.ID, "首次建置", planJSON(t))
	if _, err := s.Activate(ctx, approver, d.ID, verify(d.SaveNo)); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMachine(ctx, admin, m3.ID); !errors.Is(err, ErrMachineLive) {
		t.Fatalf("已上線的機台不得直接刪除：%v", err)
	}
	if _, err := s.Unpublish(ctx, editor, m3.ID, "建錯機台"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("編輯者不得退回：%v", err)
	}
	// 退回前開的草稿，退回後不能再上線
	stale, err := s.CreateDraft(ctx, editor, m3.ID, "下一批", nil)
	if err != nil {
		t.Fatal(err)
	}
	back, err := s.Unpublish(ctx, approver, m3.ID, "建錯機台")
	if err != nil {
		t.Fatal(err)
	}
	if back.LiveRevisionID != nil || back.Role != RoleApprover {
		t.Fatalf("退回後應無線上版：%+v", back)
	}
	if _, err := s.Unpublish(ctx, approver, m3.ID, "again"); !errors.Is(err, ErrMachineNotLive) {
		t.Fatalf("未上線不需退回：%v", err)
	}
	if _, err := s.Activate(ctx, approver, stale.ID, verify(stale.SaveNo)); !errors.Is(err, ErrStaleBase) {
		t.Fatalf("退回前的草稿不得上線：%v", err)
	}
	detail, _ := s.GetMachine(ctx, admin, m3.ID)
	if len(detail.Revisions) != 1 {
		t.Fatalf("退回不應刪除版本紀錄：%+v", detail.Revisions)
	}
	if err := s.DeleteMachine(ctx, admin, m3.ID); err != nil {
		t.Fatalf("退回後應可刪除：%v", err)
	}
}
