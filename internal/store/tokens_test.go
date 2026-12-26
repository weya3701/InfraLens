package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// 驗收：核准者凍結發佈版本後，限定客戶的 API 權杖只能讀到該客戶的版本；
// 撤銷或過期後立即失效。發佈不改變狀態也不關閉草稿。
func TestReleaseAndTokens(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	admin, err := testActor(s, "Admin", true)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := testActor(s, "Editor", false)
	if err != nil {
		t.Fatal(err)
	}
	m, d, err := s.RegisterMachine(ctx, admin, unique("客戶-"), "M01", "首次建置", planJSON(t))
	if err != nil {
		t.Fatal(err)
	}
	grant(t, s, admin, m.ID, editor, RoleEditor)

	if _, err := s.Release(ctx, editor, d.ID, d.SaveNo, "REL-1", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("編輯者不能發佈：%v", err)
	}
	dry, err := s.Release(ctx, admin, d.ID, d.SaveNo, "", true)
	if err != nil || !blockingIssues(dry.Issues) {
		t.Fatalf("缺發佈單號應阻擋：%+v %v", dry, err)
	}
	var lerr *LifecycleError
	if _, err := s.Release(ctx, admin, d.ID, d.SaveNo, " ", false); !errors.As(err, &lerr) {
		t.Fatalf("缺發佈單號應回傳 LifecycleError：%v", err)
	}
	res, err := s.Release(ctx, admin, d.ID, d.SaveNo, "REL-1", false)
	if err != nil || res.Revision == nil || res.Revision.Kind != "release" || *res.Revision.OrderRef != "REL-1" || res.Draft.SaveNo != d.SaveNo+1 {
		t.Fatalf("發佈：%+v %v", res, err)
	}
	if _, err := s.SaveDraft(ctx, admin, d.ID, res.Draft.SaveNo, res.Draft.Document); err != nil {
		t.Fatalf("發佈後草稿應保持開啟：%v", err)
	}
	if live, total := progress(t, res.Draft.Document); live != 0 || total == 0 {
		t.Fatalf("發佈不應改變狀態：%d／%d", live, total)
	}

	// 權杖：限定客戶、全部客戶、撤銷、過期
	if _, _, err := s.CreateToken(ctx, editor, NewToken{Name: "x"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("非管理員不能建立權杖：%v", err)
	}
	var customerID string
	if err := s.pool.QueryRow(ctx, `SELECT customer_id FROM machines WHERE id = $1`, m.ID).Scan(&customerID); err != nil {
		t.Fatal(err)
	}
	tok, secret, err := s.CreateToken(ctx, admin, NewToken{Name: "deploy", CustomerID: &customerID})
	if err != nil || !strings.HasPrefix(secret, TokenPrefix) || tok.Customer == nil {
		t.Fatalf("建立權杖：%+v %v", tok, err)
	}
	c, err := s.ClientByToken(ctx, secret)
	if err != nil || c.TokenID != tok.ID {
		t.Fatalf("以權杖驗證：%+v %v", c, err)
	}
	if _, err := s.ClientByToken(ctx, secret+"x"); !errors.Is(err, ErrBadToken) {
		t.Fatalf("錯誤權杖應被拒絕：%v", err)
	}
	found, err := s.ClientMachineByCode(ctx, c, m.Customer, "M01")
	if err != nil || found.ID != m.ID {
		t.Fatalf("以客戶與代號查詢：%+v %v", found, err)
	}
	revs, err := s.ClientRevisions(ctx, c, m.ID, "release")
	if err != nil || len(revs) != 1 || revs[0].ID != res.Revision.ID {
		t.Fatalf("發佈版本清單：%+v %v", revs, err)
	}
	rev, sum, err := s.ClientRevision(ctx, c, res.Revision.ID)
	if err != nil || len(sum) != 32 || len(rev.Document) == 0 {
		t.Fatalf("讀取版本：%v", err)
	}

	other, _, err := s.RegisterMachine(ctx, admin, unique("其他-"), "M01", "首次建置", planJSON(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClientMachine(ctx, c, other.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("限定客戶的權杖不應看到其他客戶：%v", err)
	}
	list, err := s.ClientMachines(ctx, c, "")
	if err != nil || len(list) != 1 {
		t.Fatalf("限定客戶的機台清單：%+v %v", list, err)
	}

	_, wide, err := s.CreateToken(ctx, admin, NewToken{Name: "all"})
	if err != nil {
		t.Fatal(err)
	}
	cw, _ := s.ClientByToken(ctx, wide)
	if _, err := s.ClientMachine(ctx, cw, other.ID); err != nil {
		t.Fatalf("全客戶權杖應看到所有機台：%v", err)
	}

	if err := s.RevokeToken(ctx, admin, tok.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeToken(ctx, admin, tok.ID); err != nil {
		t.Fatalf("重複撤銷應無害：%v", err)
	}
	if _, err := s.ClientByToken(ctx, secret); !errors.Is(err, ErrBadToken) {
		t.Fatalf("撤銷後應失效：%v", err)
	}
	past := time.Now().Add(-time.Hour)
	if _, _, err := s.CreateToken(ctx, admin, NewToken{Name: "old", ExpiresAt: &past}); err == nil {
		t.Fatal("過去的到期時間應被拒絕")
	}
	soon := time.Now().Add(time.Hour)
	expiring, short, err := s.CreateToken(ctx, admin, NewToken{Name: "short", ExpiresAt: &soon})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE api_tokens SET expires_at = now() - interval '1 second' WHERE id = $1`, expiring.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClientByToken(ctx, short); !errors.Is(err, ErrBadToken) {
		t.Fatalf("過期後應失效：%v", err)
	}
}
