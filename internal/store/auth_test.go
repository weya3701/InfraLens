package store

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestPasswordHash(t *testing.T) {
	h, err := hashPassword("密碼也可以是中文的長句子")
	if err != nil || !strings.HasPrefix(h, "$argon2id$v=19$") {
		t.Fatal(h, err)
	}
	if !verifyPassword("密碼也可以是中文的長句子", h) || verifyPassword("wrong", h) || verifyPassword("x", "garbage") {
		t.Fatal("verify")
	}
	if h2, _ := hashPassword("密碼也可以是中文的長句子"); h2 == h {
		t.Fatal("salt must differ")
	}
	if checkPasswordPolicy("short") == nil || checkPasswordPolicy(strings.Repeat("a", 300)) == nil || checkPasswordPolicy("long enough!") != nil {
		t.Fatal("policy")
	}
}

func TestLoginAndSessions(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	admin, err := testActor(s, "Root", true)
	if err != nil {
		t.Fatal(err)
	}
	u, err := testActor(s, "Dana", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(ctx, nil, NewUser{Username: strings.ToUpper(u.Username), DisplayName: "dup", Password: testPassword}); !errors.Is(err, ErrExists) {
		t.Fatalf("帳號不分大小寫且唯一：%v", err)
	}
	var input *InputError
	if _, err := s.CreateUser(ctx, nil, NewUser{Username: "x", DisplayName: "x", Password: testPassword}); !errors.As(err, &input) {
		t.Fatalf("帳號格式：%v", err)
	}

	got, err := s.Login(ctx, strings.ToUpper(u.Username), testPassword)
	if err != nil || got.ID != u.ID || got.Admin {
		t.Fatalf("登入：%+v %v", got, err)
	}
	for _, c := range [][2]string{{u.Username, "wrong password"}, {"nobody-here", testPassword}} {
		if _, err := s.Login(ctx, c[0], c[1]); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("錯誤的帳密 %v：%v", c, err)
		}
	}

	token, _, err := s.CreateSession(ctx, got)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := s.SessionActor(ctx, token); err != nil || a.ID != u.ID {
		t.Fatalf("工作階段：%+v %v", a, err)
	}
	if _, err := s.SessionActor(ctx, token+"x"); !errors.Is(err, ErrNoSession) {
		t.Fatal("偽造權杖")
	}
	// 閒置逾時
	s.pool.Exec(ctx, `UPDATE sessions SET expires_at = now() - interval '1 second' WHERE token_hash = $1`, tokenHash(token))
	if _, err := s.SessionActor(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Fatal("過期的工作階段應失效")
	}
	// 絕對期限
	t2, _, _ := s.CreateSession(ctx, got)
	s.pool.Exec(ctx, `UPDATE sessions SET created_at = now() - interval '8 days' WHERE token_hash = $1`, tokenHash(t2))
	if _, err := s.SessionActor(ctx, t2); !errors.Is(err, ErrNoSession) {
		t.Fatal("超過絕對期限應失效")
	}

	// 變更密碼：目前工作階段保留，其他登出
	keep, _, _ := s.CreateSession(ctx, got)
	other, _, _ := s.CreateSession(ctx, got)
	if err := s.ChangePassword(ctx, got, keep, "wrong", "another long password"); !errors.Is(err, ErrBadCredentials) {
		t.Fatal("目前密碼錯誤應拒絕")
	}
	if err := s.ChangePassword(ctx, got, keep, testPassword, "another long password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionActor(ctx, keep); err != nil {
		t.Fatal("目前工作階段應保留")
	}
	if _, err := s.SessionActor(ctx, other); !errors.Is(err, ErrNoSession) {
		t.Fatal("其他工作階段應登出")
	}
	if _, err := s.Login(ctx, u.Username, "another long password"); err != nil {
		t.Fatal(err)
	}

	// 管理員停用帳號：立即登出且無法登入
	disabled := true
	if _, err := s.UpdateUser(ctx, admin, u.ID, UserPatch{Disabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionActor(ctx, keep); !errors.Is(err, ErrNoSession) {
		t.Fatal("停用後應登出")
	}
	if _, err := s.Login(ctx, u.Username, "another long password"); !errors.Is(err, ErrBadCredentials) {
		t.Fatal("停用的帳號不能登入")
	}
	// 管理員不能停用自己或取消自己的管理員權限
	if _, err := s.UpdateUser(ctx, admin, admin.ID, UserPatch{Disabled: &disabled}); !errors.As(err, &input) {
		t.Fatalf("停用自己：%v", err)
	}
	// 一般使用者不能管理帳號
	if _, err := s.UpdateUser(ctx, got, admin.ID, UserPatch{Disabled: &disabled}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("一般使用者管理帳號：%v", err)
	}
	if _, err := s.ListUsers(ctx, got); !errors.Is(err, ErrForbidden) {
		t.Fatal("一般使用者不能列出帳號")
	}
}

// 驗收：沒有該客戶權限的使用者，無法讀取、匯出或推知其機台資料；
// 各角色只能做其權限內的操作。
func TestRoles(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	admin, _ := testActor(s, "Admin", true)
	viewer, _ := testActor(s, "Viewer", false)
	editor, _ := testActor(s, "Editor", false)
	approver, _ := testActor(s, "Approver", false)
	outsider, _ := testActor(s, "Outsider", false)

	if _, err := s.CreateMachine(ctx, editor, unique("禁止-"), "M01"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("非管理員不能登錄機台：%v", err)
	}
	m, err := s.CreateMachine(ctx, admin, unique("權限-"), "M01")
	if err != nil {
		t.Fatal(err)
	}
	grant(t, s, admin, m.ID, viewer, RoleViewer)
	grant(t, s, admin, m.ID, editor, RoleEditor)
	grant(t, s, admin, m.ID, approver, RoleApprover)
	if err := s.SetMember(ctx, editor, "00000000-0000-0000-0000-000000000000", viewer.ID, RoleEditor); !errors.Is(err, ErrForbidden) {
		t.Fatal("非管理員不能指派成員")
	}

	draft, err := s.CreateDraft(ctx, editor, m.ID, "編輯者草稿", sampleJSON(t))
	if err != nil || draft.Role != RoleEditor {
		t.Fatalf("編輯者建立草稿：%v %s", err, draft.Role)
	}
	if _, err := s.CreateDraft(ctx, viewer, m.ID, "檢視者草稿", sampleJSON(t)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("檢視者不能建立草稿：%v", err)
	}
	if d, err := s.GetDraft(ctx, viewer, draft.ID); err != nil || d.Role != RoleViewer {
		t.Fatalf("檢視者可讀取：%v", err)
	}
	if _, err := s.SaveDraft(ctx, viewer, draft.ID, draft.SaveNo, draft.Document); !errors.Is(err, ErrForbidden) {
		t.Fatalf("檢視者不能儲存：%v", err)
	}
	saved, err := s.SaveDraft(ctx, editor, draft.ID, draft.SaveNo, draft.Document)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Activate(ctx, editor, draft.ID, verify(saved.SaveNo)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("編輯者不能上線：%v", err)
	}
	if _, err := s.Order(ctx, editor, draft.ID, saved.SaveNo, "PO", []string{"h"}, true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("編輯者不能下單（含試算）：%v", err)
	}
	res, err := s.Activate(ctx, approver, draft.ID, verify(saved.SaveNo))
	if err != nil || res.Machine.Role != RoleApprover {
		t.Fatalf("核准者上線：%v", err)
	}

	// 非成員：清單看不到，讀取一律回傳找不到
	list, _ := s.ListMachines(ctx, outsider)
	for _, x := range list {
		if x.ID == m.ID {
			t.Fatal("非成員不應看到機台")
		}
	}
	if _, err := s.GetMachine(ctx, outsider, m.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("非成員讀取機台：%v", err)
	}
	if _, err := s.GetDraft(ctx, outsider, draft.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("非成員讀取草稿：%v", err)
	}
	if _, err := s.GetRevision(ctx, outsider, res.Revision.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("非成員讀取版本：%v", err)
	}
	if _, err := s.SaveDraft(ctx, outsider, draft.ID, 1, draft.Document); !errors.Is(err, ErrNotFound) {
		t.Fatalf("非成員儲存：%v", err)
	}
	// 成員可看到，且帶出自己的角色
	list, _ = s.ListMachines(ctx, viewer)
	found := false
	for _, x := range list {
		if x.ID == m.ID && x.Role == RoleViewer {
			found = true
		}
	}
	if !found {
		t.Fatal("檢視者應在清單看到機台與角色")
	}
	// 移除成員後立即失去存取
	var customerID string
	s.pool.QueryRow(ctx, `SELECT customer_id FROM machines WHERE id = $1`, m.ID).Scan(&customerID)
	if err := s.RemoveMember(ctx, admin, customerID, viewer.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDraft(ctx, viewer, draft.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("移除成員後：%v", err)
	}
	members, err := s.ListMembers(ctx, admin, customerID)
	if err != nil || len(members) != 2 {
		t.Fatalf("成員清單：%+v %v", members, err)
	}
}
