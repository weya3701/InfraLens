package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weya3701/InfraLens/internal/model"
)

// Integration tests run against a real PostgreSQL. Use
// `infra/scripts/db.sh gotest`, which builds a fresh infralens_test database
// and sets INFRALENS_TEST_DATABASE_URL.
func testURL(t *testing.T) string {
	url := os.Getenv("INFRALENS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("未設定 INFRALENS_TEST_DATABASE_URL，略過資料庫整合測試（請用 infra/scripts/db.sh gotest）")
	}
	return url
}

func latest(t *testing.T) string {
	files, err := filepath.Glob("../../infra/postgres/migrations/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal("找不到 migration 檔案")
	}
	return strings.TrimSuffix(filepath.Base(files[len(files)-1]), ".sql")
}

func sampleJSON(t *testing.T) []byte {
	b, err := os.ReadFile("../../examples/ACME-M01.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := model.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// testActor creates a password user and returns it as an actor.
func testActor(s *Store, name string, admin bool) (Actor, error) {
	u, err := s.CreateUser(context.Background(), nil, NewUser{
		Username: unique(strings.ToLower(name) + "-"), DisplayName: name, Password: testPassword, Admin: admin,
	})
	return Actor{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Admin: u.Admin}, err
}

const testPassword = "correct horse battery"

// grant gives user a role on the machine's customer.
func grant(t *testing.T, s *Store, admin Actor, machineID string, user Actor, role string) {
	t.Helper()
	var customerID string
	if err := s.pool.QueryRow(context.Background(), `SELECT customer_id FROM machines WHERE id = $1`, machineID).Scan(&customerID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMember(context.Background(), admin, customerID, user.ID, role); err != nil {
		t.Fatal(err)
	}
}

func unique(prefix string) string {
	b := make([]byte, 4)
	rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func open(t *testing.T) *Store {
	s, err := Open(context.Background(), testURL(t), latest(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestSchemaVersionCheck(t *testing.T) {
	url := testURL(t)
	ctx := context.Background()
	if _, err := Open(ctx, url, "9999_future"); err == nil || !strings.Contains(err.Error(), "migrate") {
		t.Fatalf("落後的資料庫應被拒絕：%v", err)
	}
	if _, err := Open(ctx, url, "0000_old"); err == nil || !strings.Contains(err.Error(), "更新 InfraLens") {
		t.Fatalf("較新的資料庫應被拒絕：%v", err)
	}
	open(t)
}

func TestDraftLifecycle(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, err := testActor(s, "Alice", true)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := testActor(s, "Bob", false)
	if err != nil {
		t.Fatal(err)
	}

	customer, code := unique("客戶-"), "M01"
	m, err := s.CreateMachine(ctx, alice, customer, code)
	if err != nil || m.Customer != customer || m.Code != code || m.LiveRevisionID != nil {
		t.Fatalf("建立機台：%+v %v", m, err)
	}
	if _, err := s.CreateMachine(ctx, alice, customer, code); !errors.Is(err, ErrExists) {
		t.Fatalf("重複機台應回傳 ErrExists：%v", err)
	}
	grant(t, s, alice, m.ID, bob, RoleEditor)
	if _, err := s.CreateMachine(ctx, alice, customer, "M02"); err != nil {
		t.Fatalf("同客戶第二台機台：%v", err)
	}

	if _, err := s.CreateDraft(ctx, alice, m.ID, "首次建置", nil); !errors.Is(err, ErrNoBase) {
		t.Fatalf("無線上版本且未提供文件應被拒絕：%v", err)
	}
	draft, err := s.CreateDraft(ctx, alice, m.ID, "首次建置", sampleJSON(t))
	if err != nil {
		t.Fatal(err)
	}
	if draft.SaveNo != 1 || draft.SchemaVersion != model.SchemaVersion || draft.CreatedBy != "Alice" {
		t.Fatalf("草稿：%+v", draft.DraftInfo)
	}
	var doc model.Document
	if err := json.Unmarshal(draft.Document, &doc); err != nil {
		t.Fatal(err)
	}
	if mm := doc["machine"].(map[string]any); mm["customer"] != customer || mm["id"] != code {
		t.Fatalf("客戶與機台代號須以資料表為準：%v", mm)
	}

	// Alice 儲存成功，Bob 以舊序號儲存則衝突，且不寫入
	doc["machine"].(map[string]any)["ownerTeam"] = "Alice 團隊"
	aliceDoc, _ := json.Marshal(doc)
	saved, err := s.SaveDraft(ctx, alice, draft.ID, 1, aliceDoc)
	if err != nil || saved.SaveNo != 2 {
		t.Fatalf("Alice 儲存：%+v %v", saved.DraftInfo, err)
	}
	var conflict *ConflictError
	if _, err := s.SaveDraft(ctx, bob, draft.ID, 1, sampleJSON(t)); !errors.As(err, &conflict) {
		t.Fatalf("Bob 應遇到衝突：%v", err)
	}
	if conflict.Current.SaveNo != 2 || !strings.Contains(string(conflict.Current.Document), "Alice 團隊") {
		t.Fatalf("衝突須回傳最新內容：%+v", conflict.Current.DraftInfo)
	}

	// 驗證失敗不寫入
	var invalid *ValidationError
	if _, err := s.SaveDraft(ctx, bob, draft.ID, 2, []byte(`{"schemaVersion":"4.3"}`)); !errors.As(err, &invalid) || !invalid.Report.Invalid() {
		t.Fatalf("無效文件應回傳 ValidationError：%v", err)
	}
	if _, err := s.SaveDraft(ctx, bob, draft.ID, 2, []byte(`not json`)); !errors.As(err, &invalid) {
		t.Fatalf("非 JSON 應回傳 ValidationError：%v", err)
	}
	got, err := s.GetDraft(ctx, alice, draft.ID)
	if err != nil || got.SaveNo != 2 || got.SavedBy != "Alice" {
		t.Fatalf("失敗的儲存不得改變草稿：%+v %v", got.DraftInfo, err)
	}

	detail, err := s.GetMachine(ctx, alice, m.ID)
	if err != nil || detail.Machine.OpenDrafts != 1 || len(detail.Drafts) != 1 || detail.Drafts[0].ID != draft.ID || len(detail.Revisions) != 0 {
		t.Fatalf("機台草稿清單：%+v %v", detail, err)
	}
	list, err := s.ListMachines(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, x := range list {
		if x.Customer == customer {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("清單應列出該客戶兩台機台，實際 %d", found)
	}

	var actions []string
	rows, err := s.pool.Query(ctx, `SELECT action FROM audit_log WHERE machine_id = $1 ORDER BY id`, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a string
		rows.Scan(&a)
		actions = append(actions, a)
	}
	if strings.Join(actions, ",") != "machine.create,draft.create" {
		t.Fatalf("稽核紀錄：%v", actions)
	}

	if _, err := s.GetDraft(ctx, alice, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在的草稿：%v", err)
	}
}

// 兩人同時以相同序號儲存，只有一人成功。
func TestConcurrentSave(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	u, _ := testActor(s, "C", true)
	m, err := s.CreateMachine(ctx, u, unique("並行-"), "M01")
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.CreateDraft(ctx, u, m.ID, "並行", sampleJSON(t))
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	errs := make(chan error, n)
	for range n {
		go func() {
			_, err := s.SaveDraft(ctx, u, d.ID, 1, sampleJSON(t))
			errs <- err
		}()
	}
	ok, conflicts := 0, 0
	for range n {
		var c *ConflictError
		switch err := <-errs; {
		case err == nil:
			ok++
		case errors.As(err, &c):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	if ok != 1 || conflicts != n-1 {
		t.Fatalf("成功 %d 次、衝突 %d 次", ok, conflicts)
	}
}

// 以文件登錄機台：機台與第一份草稿同時建立；文件無效時兩者都不建立。
func TestRegisterMachineWithDocument(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	admin, _ := testActor(s, "Reg", true)
	customer := unique("登錄-")
	m, d, err := s.RegisterMachine(ctx, admin, customer, "M01", "首次建置", sampleJSON(t))
	if err != nil || d == nil || d.Title != "首次建置" || d.SaveNo != 1 || m.OpenDrafts != 1 {
		t.Fatalf("登錄：%+v %+v %v", m, d, err)
	}
	if !strings.Contains(string(d.Document), customer) {
		t.Fatal("文件應寫入資料表的客戶名稱")
	}
	var invalid *ValidationError
	if _, _, err := s.RegisterMachine(ctx, admin, customer, "M02", "壞", []byte(`{"schemaVersion":"4.3"}`)); !errors.As(err, &invalid) {
		t.Fatalf("無效文件：%v", err)
	}
	list, _ := s.ListMachines(ctx, admin)
	for _, x := range list {
		if x.Customer == customer && x.Code == "M02" {
			t.Fatal("文件無效時不應留下機台")
		}
	}
	editor, _ := testActor(s, "RegEditor", false)
	if _, _, err := s.RegisterMachine(ctx, editor, unique("x-"), "M01", "t", sampleJSON(t)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("非管理員登錄：%v", err)
	}
}

// 完整架構樣版可直接登錄為新機台，並以全部項目下單凍版。
func TestRegisterTemplate(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	admin, _ := testActor(s, "Tpl", true)
	raw, err := os.ReadFile("../../examples/template-full.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := model.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(d)
	m, draft, err := s.RegisterMachine(ctx, admin, unique("樣版-"), "TPL-01", "首次建置", body)
	if err != nil {
		t.Fatal(err)
	}
	items := []string{"rackA", "rackB", "fw1", "sw1", "sw2", "app1", "app2", "gpu1", "db1"}
	res, err := s.Order(ctx, admin, draft.ID, draft.SaveNo, "PO-TPL", items, false)
	if err != nil || len(res.Revision.Items) != len(items) {
		t.Fatalf("樣版下單：%+v %v", res, err)
	}
	if detail, _ := s.GetMachine(ctx, admin, m.ID); len(detail.Revisions) != 1 {
		t.Fatal("應有一份下單基準")
	}
}
