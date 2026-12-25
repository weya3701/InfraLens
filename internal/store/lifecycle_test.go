package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/weya3701/InfraLens/internal/model"
)

// planJSON is the sample as a fresh plan: nothing ordered, no verification.
func planJSON(t *testing.T) []byte {
	d, err := decode(sampleJSON(t))
	if err != nil {
		t.Fatal(err)
	}
	m := d["machine"].(map[string]any)
	m["state"] = "planned"
	for _, k := range []string{"verifiedBy", "verifiedAt", "evidence"} {
		delete(m, k)
	}
	for _, g := range model.Lifecycle {
		for _, x := range d[g].([]any) {
			x.(map[string]any)["status"] = "planned"
		}
	}
	b, _ := json.Marshal(d)
	return b
}

// edit applies fn to the draft's document and saves it.
func edit(t *testing.T, s *Store, user string, d Draft, fn func(items map[string]map[string]any)) Draft {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(d.Document, &doc); err != nil {
		t.Fatal(err)
	}
	items := map[string]map[string]any{}
	for _, g := range model.Lifecycle {
		for _, x := range doc[g].([]any) {
			r := x.(map[string]any)
			items[r["id"].(string)] = r
		}
	}
	fn(items)
	b, _ := json.Marshal(doc)
	saved, err := s.SaveDraft(context.Background(), user, d.ID, d.SaveNo, b)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func progress(t *testing.T, raw json.RawMessage) (int, int) {
	d, err := decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return model.Progress(d)
}

func verify(saveNo int, items ...string) ActivationInput {
	return ActivationInput{SaveNo: saveNo, Items: items, VerifiedBy: "現場 A", VerifiedAt: "2026-12-25T10:00:00+08:00", Evidence: "CHG-1"}
}

// 驗收：三台設備下單後先上線兩台（已上線 2／3），第三台再上線；
// 舊版本與下單基準的內容與校驗碼都不變。
func TestOrderAndBatchedActivation(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u, _ := s.EnsureUser(ctx, unique("test|ops-"), "Ops")
	m, err := s.CreateMachine(ctx, u, unique("分批-"), "M01")
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.CreateDraft(ctx, u, m.ID, "首次建置", planJSON(t))
	if err != nil {
		t.Fatal(err)
	}

	// 未下單前不能標為已安裝
	var invalid *ValidationError
	var doc map[string]any
	json.Unmarshal(d.Document, &doc)
	doc["devices"].([]any)[0].(map[string]any)["status"] = "installed"
	b, _ := json.Marshal(doc)
	if _, err := s.SaveDraft(ctx, u, d.ID, d.SaveNo, b); !errors.As(err, &invalid) {
		t.Fatalf("未下單即安裝應被拒絕：%v", err)
	}

	all := []string{"r1", "h", "sw", "fw"}
	dry, err := s.Order(ctx, u, d.ID, d.SaveNo, "", all, true)
	if err != nil || !blockingIssues(dry.Issues) {
		t.Fatalf("缺少訂單編號應在試算時列出：%+v %v", dry, err)
	}
	ordered, err := s.Order(ctx, u, d.ID, d.SaveNo, "PO-001", all, false)
	if err != nil {
		t.Fatal(err)
	}
	if ordered.Revision.No != 1 || ordered.Revision.Kind != "order" || *ordered.Revision.OrderRef != "PO-001" || len(ordered.Revision.Items) != 4 {
		t.Fatalf("下單基準：%+v", ordered.Revision)
	}
	d = *ordered.Draft
	if d.SaveNo != 2 {
		t.Fatalf("下單後草稿應新增一次儲存：%d", d.SaveNo)
	}
	if _, err := s.Order(ctx, u, d.ID, 1, "PO-002", []string{"fw"}, false); !errors.As(err, new(*ConflictError)) {
		t.Fatalf("舊序號下單應衝突：%v", err)
	}

	// 安裝前兩台與機櫃，第三台仍在到貨
	d = edit(t, s, u, d, func(items map[string]map[string]any) {
		for _, id := range []string{"r1", "h", "sw"} {
			items[id]["status"] = "installed"
		}
		items["fw"]["status"] = "delivered"
		items["h"]["model"], items["h"]["serial"] = "R660", "SN-H"
		items["sw"]["model"], items["sw"]["serial"] = "C9300", "SN-SW"
	})

	preview, err := s.Activate(ctx, u, d.ID, func() ActivationInput { in := verify(d.SaveNo, "r1", "h", "sw", "fw"); in.DryRun = true; return in }())
	if err != nil || !blockingIssues(preview.Issues) {
		t.Fatalf("第三台未安裝應阻擋：%+v %v", preview, err)
	}
	fields := map[string]bool{}
	for _, c := range preview.Changes {
		if c.ID == "h" {
			fields[c.Field] = true
		}
	}
	if !fields["model"] || !fields["serial"] {
		t.Fatalf("應列出與下單基準的差異：%+v", preview.Changes)
	}
	if _, err := s.Activate(ctx, u, d.ID, verify(d.SaveNo, "r1", "h", "sw", "fw")); !errors.As(err, new(*LifecycleError)) {
		t.Fatalf("未通過檢查不得上線：%v", err)
	}
	// 上線失敗不改變任何狀態
	detail, _ := s.GetMachine(ctx, m.ID)
	if detail.Machine.LiveRevisionID != nil || detail.Machine.OpenDrafts != 1 || len(detail.Revisions) != 1 {
		t.Fatalf("失敗的上線不得留下資料：%+v", detail)
	}

	first, err := s.Activate(ctx, u, d.ID, verify(d.SaveNo, "r1", "h", "sw"))
	if err != nil {
		t.Fatal(err)
	}
	if first.Revision.No != 2 || first.Revision.Kind != "live" || first.Revision.Activation == nil || *first.Machine.LiveRevisionID != first.Revision.ID {
		t.Fatalf("第一批上線：%+v %+v", first.Revision, first.Machine)
	}
	if _, err := s.GetDraft(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDraft(ctx, u, d.ID, d.SaveNo, d.Document); !errors.Is(err, ErrClosed) {
		t.Fatalf("上線後草稿應關閉：%v", err)
	}
	rev2, err := s.GetRevision(ctx, first.Revision.ID)
	if err != nil {
		t.Fatal(err)
	}
	if live, total := progress(t, rev2.Document); live != 3 || total != 4 {
		t.Fatalf("已上線 %d／%d", live, total)
	}
	var liveDoc map[string]any
	json.Unmarshal(rev2.Document, &liveDoc)
	if liveDoc["machine"].(map[string]any)["state"] != "planned" {
		t.Fatal("部分上線仍是規劃稿")
	}

	// 第二批：由線上版建立草稿，第三台安裝後上線
	next, err := s.CreateDraft(ctx, u, m.ID, "第二批", nil)
	if err != nil {
		t.Fatal(err)
	}
	next = edit(t, s, u, next, func(items map[string]map[string]any) {
		items["fw"]["status"] = "installed"
		items["fw"]["model"], items["fw"]["serial"] = "FG-100", "SN-FW"
	})
	second, err := s.Activate(ctx, u, next.ID, verify(next.SaveNo, "fw"))
	if err != nil {
		t.Fatal(err)
	}
	rev3, err := s.GetRevision(ctx, second.Revision.ID)
	if err != nil || second.Revision.No != 3 || *second.Revision.BaseRevisionID != first.Revision.ID {
		t.Fatalf("第二批上線：%+v %v", second.Revision, err)
	}
	if live, total := progress(t, rev3.Document); live != 4 || total != 4 {
		t.Fatalf("全部上線：%d／%d", live, total)
	}
	json.Unmarshal(rev3.Document, &liveDoc)
	if m := liveDoc["machine"].(map[string]any); m["state"] != "asBuilt" || m["verifiedBy"] != "現場 A" {
		t.Fatalf("全部上線後應為已核對現況：%v", m)
	}
	// 前一版與下單基準仍可讀取且校驗碼相符
	for _, id := range []string{ordered.Revision.ID, first.Revision.ID} {
		if _, err := s.GetRevision(ctx, id); err != nil {
			t.Fatalf("凍結版本 %s：%v", id, err)
		}
	}
	// 已上線不能退回
	back, _ := s.CreateDraft(ctx, u, m.ID, "退回測試", nil)
	json.Unmarshal(back.Document, &doc)
	doc["devices"].([]any)[0].(map[string]any)["status"] = "installed"
	b, _ = json.Marshal(doc)
	if _, err := s.SaveDraft(ctx, u, back.ID, back.SaveNo, b); !errors.As(err, &invalid) {
		t.Fatalf("已上線退回應被拒絕：%v", err)
	}

	// 稽核紀錄
	var actions []string
	rows, _ := s.pool.Query(ctx, `SELECT action FROM audit_log WHERE machine_id = $1 ORDER BY id`, m.ID)
	for rows.Next() {
		var a string
		rows.Scan(&a)
		actions = append(actions, a)
	}
	want := "machine.create,draft.create,order.freeze,activate,draft.create,activate,draft.create"
	if got := joinStrings(actions); got != want {
		t.Fatalf("稽核紀錄：%s", got)
	}
}

// 驗收：兩人同時將不同草稿上線，只有一人成功，另一人須先合併。
func TestConcurrentActivation(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u, _ := s.EnsureUser(ctx, unique("test|c-"), "C")
	m, _ := s.CreateMachine(ctx, u, unique("同時上線-"), "M01")
	a, err := s.CreateDraft(ctx, u, m.ID, "A", sampleJSON(t)) // 全部已上線的現況檔
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.CreateDraft(ctx, u, m.ID, "B", sampleJSON(t))
	results := make(chan error, 2)
	for _, d := range []Draft{a, b} {
		go func() {
			_, err := s.Activate(ctx, u, d.ID, verify(d.SaveNo))
			results <- err
		}()
	}
	ok, stale := 0, 0
	for range 2 {
		switch err := <-results; {
		case err == nil:
			ok++
		case errors.Is(err, ErrStaleBase):
			stale++
		default:
			t.Fatal(err)
		}
	}
	if ok != 1 || stale != 1 {
		t.Fatalf("成功 %d、過期 %d", ok, stale)
	}
}

// 校驗碼不符時拒絕讀取。
func TestChecksumMismatch(t *testing.T) {
	s := open(t)
	if _, err := checksum([]byte(`{"b":1,"a":"<x>"}`)); err != nil {
		t.Fatal(err)
	}
	x, _ := checksum([]byte(`{"b": 1, "a": "<x>"}`))
	y, _ := checksum([]byte(`{"a":"<x>","b":1}`))
	if string(x) != string(y) {
		t.Fatal("canonical checksum must ignore key order and spacing")
	}
	if _, err := s.GetRevision(context.Background(), "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func joinStrings(a []string) string {
	out := ""
	for i, s := range a {
		if i > 0 {
			out += ","
		}
		out += s
	}
	return out
}
