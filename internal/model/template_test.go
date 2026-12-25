package model

import (
	"os"
	"strings"
	"testing"
)

func template(t *testing.T) Document {
	t.Helper()
	raw, err := os.ReadFile("../../examples/template-full.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, old, err := Decode(raw)
	if err != nil || old {
		t.Fatal(err)
	}
	return d
}

// 樣版必須完全通過驗證（連提醒都沒有），並涵蓋每一類資料與每個列舉值，
// 才能當作新機台的起點與欄位寫法參考。
func TestTemplateIsCompleteAndClean(t *testing.T) {
	d := template(t)
	r := Analyze(d)
	if len(r.Issues) != 0 {
		t.Fatalf("樣版不應有任何問題：%+v", r.Issues)
	}
	for _, g := range Groups {
		if len(list(d, g)) == 0 {
			t.Errorf("樣版缺少 %s", g)
		}
	}
	used := map[string]map[string]bool{}
	mark := func(key, value string) {
		if used[key] == nil {
			used[key] = map[string]bool{}
		}
		used[key][value] = true
	}
	for _, g := range Groups {
		for _, x := range list(d, g) {
			r := row(x)
			for _, key := range []string{"kind", "zone", "type", "protocol", "action"} {
				if s := Str(r, key); s != "" {
					mark(g+"."+key, s)
				}
			}
			if h := row(r["healthCheck"]); h != nil {
				mark("health.type", Str(h, "type"))
			}
		}
	}
	want := map[string]string{
		"devices.kind":      "server|switch|firewall",
		"networks.zone":     "external|dmz|internal",
		"software.kind":     "inHouse|thirdParty",
		"services.protocol": "tcp",
		"rules.protocol":    "tcp|udp",
		"rules.action":      "allow|deny",
		"repositories.type": "oci|http|git",
		"artifacts.type":    "image|model|binary|config",
		"health.type":       "tcp|http|manual",
	}
	for key, values := range want {
		for _, v := range strings.Split(values, "|") {
			if !used[key][v] {
				t.Errorf("樣版未使用 %s = %s", key, v)
			}
		}
	}
	// 部署順序：資料層 → 推論 → 閘道，跨設備前置
	if got := r.Stages; len(got) != 3 || len(r.Cycles) != 0 {
		t.Fatalf("部署階段：%v %v", got, r.Cycles)
	}
	if !strings.Contains(strings.Join(r.Stages[2], ","), "gate1") {
		t.Fatalf("閘道應在最後一個階段：%v", r.Stages)
	}
	if req := r.Required["infer"]; len(req) != 4 {
		t.Fatalf("推論服務應需要映像、設定與兩個啟用功能的模型：%v", req)
	}
	if req := r.Required["gate2"]; len(req) != 1 || req[0] != "aGate" {
		t.Fatalf("兩台閘道經各自設備的標籤共用同一映像：%v", req)
	}
	if live, total := Progress(d); live != 0 || total != 9 {
		t.Fatalf("樣版應全部為規劃中：%d／%d", live, total)
	}
}

// 樣版可完整走過下單凍版 → 安裝 → 分批上線。
func TestTemplateLifecycle(t *testing.T) {
	d := template(t)
	var all []string
	for id := range lifecycleRows(d) {
		all = append(all, id)
	}
	if issues := CheckOrder(d, all); len(issues) != 0 {
		t.Fatal(issues)
	}
	ApplyOrder(d, all)
	for id, r := range lifecycleRows(d) {
		r["status"] = "installed"
		if _, isRack := r["capacityU"]; !isRack {
			r["serial"] = "SN-" + id
		}
	}
	// 第一批：機櫃、網路設備與資料庫主機（PostgreSQL、備份沒有跨設備前置）
	first := []string{"rackA", "rackB", "fw1", "sw1", "sw2", "db1"}
	if b := blockingCodes(CheckActivation(d, first)); len(b) != 0 {
		t.Fatal("第一批", b)
	}
	ApplyActivation(d, first, Verification{"現場", "2026-12-25T10:00:00+08:00", "CHG-1"})
	if Analyze(d).Invalid() {
		t.Fatal(Analyze(d).Issues)
	}
	// GPU-01 的推論服務等待 APP-01 上的 Redis，單獨上線會被阻擋
	if !blockingCodes(CheckActivation(d, []string{"gpu1"}))["L26"] {
		t.Fatal("前置安裝所在設備未上線，應阻擋")
	}
	// 第二批：推論與兩台閘道主機一起上線
	rest := []string{"gpu1", "app1", "app2"}
	if b := blockingCodes(CheckActivation(d, rest)); len(b) != 0 {
		t.Fatal("第二批", b)
	}
	if !ApplyActivation(d, rest, Verification{"現場", "2026-12-26T10:00:00+08:00", "CHG-2"}) {
		t.Fatal("全部上線後應為已核對現況")
	}
	if r := Analyze(d); r.Invalid() {
		t.Fatal(r.Issues)
	}
}
