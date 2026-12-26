package model

import (
	"fmt"
	"strings"
)

// Racks and devices move through these statuses. "ordered" is set only by an
// order freeze and "live" only by an activation; the rest are edited in drafts.
var statusRank = map[string]int{"planned": 0, "ordered": 1, "delivered": 2, "installed": 3, "live": 4}

var StatusNames = map[string]string{
	"planned":   "規劃中",
	"ordered":   "已下單",
	"delivered": "已到貨",
	"installed": "已安裝",
	"live":      "已上線",
}

// Lifecycle groups are the collections that carry a status.
var Lifecycle = []string{"racks", "devices"}

func status(r Row) string { return Str(r, "status") }

// 4.2 → 4.3: an as-built document was verified on site, so everything is live.
func migrateStatus(d Document) {
	s := "planned"
	if Str(row(d["machine"]), "state") == "asBuilt" {
		s = "live"
	}
	for _, g := range Lifecycle {
		for _, x := range list(d, g) {
			if r := row(x); r != nil {
				if _, ok := r["status"]; !ok {
					r["status"] = s
				}
			}
		}
	}
	d["schemaVersion"] = "4.3"
}

// lifecycle holds the rules that need only the document itself.
func (c *checker) lifecycle() {
	for _, d := range c.tables["devices"] {
		rack := c.byID[Str(d, "rackId")]
		if rack != nil && statusRank[status(d)] >= statusRank["installed"] && statusRank[status(rack)] < statusRank["installed"] {
			c.bad("L01", d, "status", "所在機櫃未達已安裝，設備不能標為已安裝或已上線")
		}
	}
	if m := row(c.doc["machine"]); Str(m, "state") == "asBuilt" {
		if live, total := Progress(c.doc); live < total {
			c.bad("L02", m, "state", fmt.Sprintf("仍有機櫃或設備未上線（%d／%d），文件不能標為已核對現況", live, total))
		}
	}
}

// Progress counts live racks and devices.
func Progress(d Document) (live, total int) {
	for _, g := range Lifecycle {
		for _, x := range list(d, g) {
			total++
			if status(row(x)) == "live" {
				live++
			}
		}
	}
	return
}

func lifecycleRows(d Document) map[string]Row {
	out := map[string]Row{}
	for _, g := range Lifecycle {
		for _, x := range list(d, g) {
			if r := row(x); r != nil {
				out[Str(r, "id")] = r
			}
		}
	}
	return out
}

func issue(code, id, path, msg string, warning bool) Issue {
	return Issue{Code: code, ID: id, Path: path, Message: msg, Warning: warning}
}

// blocking returns the document's own blocking issues; lifecycle checks only
// make sense on a valid document.
func blocking(d Document) ([]Issue, Report) {
	r := Analyze(d)
	out := []Issue{}
	for _, i := range r.Issues {
		if !i.Warning && i.Code != "V14" {
			out = append(out, i)
		}
	}
	return out, r
}

func selection(d Document, ids []string, code string) ([]Issue, map[string]Row, map[string]bool) {
	rows := lifecycleRows(d)
	batch := map[string]bool{}
	out := []Issue{}
	for _, id := range ids {
		if rows[id] == nil {
			out = append(out, issue(code, id, "", "不是此文件的機櫃或設備", false))
		} else if batch[id] {
			out = append(out, issue(code, id, "", "重複選取", false))
		}
		batch[id] = true
	}
	return out, rows, batch
}

// CheckOrder validates an order freeze of the selected racks and devices.
func CheckOrder(d Document, ids []string) []Issue {
	out, report := blocking(d)
	if len(out) > 0 {
		return out
	}
	if len(report.Cycles) > 0 {
		out = append(out, issue("L10", "", "deployAfter", "存在部署循環，不能下單凍版", false))
	}
	if len(ids) == 0 {
		out = append(out, issue("L11", "", "", "請選擇本次下單的機櫃或設備", false))
	}
	bad, rows, _ := selection(d, ids, "L11")
	out = append(out, bad...)
	for _, id := range ids {
		if r := rows[id]; r != nil && status(r) != "planned" {
			out = append(out, issue("L12", id, "status", "只能下單規劃中的項目（目前為"+StatusNames[status(r)]+"）", false))
		}
	}
	return out
}

// CheckRelease validates a release freeze, the software deployment baseline
// that pipelines read. It changes no status, so it needs only a valid document
// without deployment cycles. Warnings (for example unpinned digests) are kept
// so the approver sees what a strict pipeline would reject.
func CheckRelease(d Document) []Issue {
	out, report := blocking(d)
	if len(out) > 0 {
		return out
	}
	if len(report.Cycles) > 0 {
		out = append(out, issue("L30", "", "deployAfter", "存在部署循環，不能發佈", false))
	}
	if len(list(d, "software")) == 0 {
		out = append(out, issue("L31", "", "software", "沒有軟體安裝，無需發佈", false))
	}
	for _, i := range report.Issues {
		if i.Warning {
			out = append(out, i)
		}
	}
	return out
}

// ApplyOrder marks the selected items as ordered.
func ApplyOrder(d Document, ids []string) {
	rows := lifecycleRows(d)
	for _, id := range ids {
		if r := rows[id]; r != nil {
			r["status"] = "ordered"
		}
	}
}

// Verification is the on-site check recorded with an activation.
type Verification struct {
	By, At, Evidence string
}

// CheckActivation validates putting the selected racks and devices live.
// An empty selection is allowed (e.g. publishing software or network changes).
func CheckActivation(d Document, selected []string) []Issue {
	out, report := blocking(d)
	if len(out) > 0 {
		return out
	}
	if len(report.Cycles) > 0 {
		out = append(out, issue("L20", "", "deployAfter", "存在部署循環，不能上線", false))
	}
	bad, rows, batch := selection(d, selected, "L21")
	out = append(out, bad...)
	liveAfter := func(id string) bool { r := rows[id]; return r != nil && (status(r) == "live" || batch[id]) }
	for _, id := range selected {
		r := rows[id]
		if r == nil {
			continue
		}
		switch status(r) {
		case "live":
			out = append(out, issue("L22", id, "status", "已上線", false))
			continue
		case "installed":
		default:
			out = append(out, issue("L23", id, "status", "尚未標為已安裝（目前為"+StatusNames[status(r)]+"）", false))
		}
		if _, isRack := r["capacityU"]; isRack {
			continue
		}
		missing := []string{}
		if Str(r, "rackId") == "" || num(r, "startU") == 0 {
			missing = append(missing, "機位")
		}
		for k, name := range map[string]string{"model": "型號", "serial": "序號"} {
			if strings.TrimSpace(Str(r, k)) == "" {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			out = append(out, issue("L24", id, "", "缺少"+strings.Join(sorted(missing), "、"), false))
		}
		if rack := Str(r, "rackId"); rack != "" && !liveAfter(rack) {
			out = append(out, issue("L25", id, "rackId", "所在機櫃未上線，也不在本批內", false))
		}
	}

	byID := map[string]Row{}
	for _, g := range Groups {
		for _, x := range list(d, g) {
			byID[Str(row(x), "id")] = row(x)
		}
	}
	softwareLive := func(id string) bool { return liveAfter(Str(byID[id], "deviceId")) }
	for _, x := range list(d, "software") {
		s := row(x)
		if !softwareLive(Str(s, "id")) {
			continue
		}
		for _, dep := range ids(s, "deployAfter") {
			if !softwareLive(dep) {
				out = append(out, issue("L26", Str(s, "id"), "deployAfter",
					"前置安裝 "+Str(byID[dep], "name")+" 位於未上線設備 "+Str(byID[Str(byID[dep], "deviceId")], "name"), false))
			}
		}
	}
	for _, x := range list(d, "links") {
		l := row(x)
		a, b := Str(byID[Str(l, "portA")], "deviceId"), Str(byID[Str(l, "portB")], "deviceId")
		if liveAfter(a) != liveAfter(b) {
			out = append(out, issue("L30", Str(l, "id"), "", "接線連到未上線設備", true))
		}
	}
	serviceLive := func(id string) bool { return softwareLive(Str(byID[id], "softwareId")) }
	for _, x := range list(d, "dependencies") {
		dep := row(x)
		if serviceLive(Str(dep, "sourceId")) != serviceLive(Str(dep, "targetId")) {
			out = append(out, issue("L31", Str(dep, "id"), "", "服務呼叫連到未上線設備", true))
		}
	}
	for _, x := range list(d, "devices") {
		r := row(x)
		if status(r) == "live" && (Str(r, "model") == "" || Str(r, "serial") == "") {
			out = append(out, issue("L32", Str(r, "id"), "", "已上線設備缺少型號或序號（舊檔匯入）", true))
		}
	}
	return out
}

// ApplyActivation marks the batch live. When every rack and device is live the
// document becomes as-built with this batch's verification; otherwise it stays
// a plan. It reports whether everything is live.
func ApplyActivation(d Document, ids []string, v Verification) bool {
	rows := lifecycleRows(d)
	for _, id := range ids {
		if r := rows[id]; r != nil {
			r["status"] = "live"
		}
	}
	m := row(d["machine"])
	live, total := Progress(d)
	if live == total {
		m["state"], m["verifiedBy"], m["verifiedAt"], m["evidence"] = "asBuilt", v.By, v.At, v.Evidence
		return true
	}
	m["state"] = "planned"
	for _, k := range []string{"verifiedBy", "verifiedAt", "evidence"} {
		delete(m, k)
	}
	return false
}

// CheckTransitions enforces status changes between two saves of a draft:
// ordered and live come only from their operations, and live is final.
func CheckTransitions(prev, next Document) []Issue {
	before, after := lifecycleRows(prev), lifecycleRows(next)
	out := []Issue{}
	inOrder := func(s string) bool { return s == "ordered" || s == "delivered" || s == "installed" }
	for id, r := range after {
		was, now := "", status(r)
		if p := before[id]; p != nil {
			was = status(p)
		}
		switch {
		case was == "live" && now != "live":
			out = append(out, issue("L40", id, "status", "已上線的項目不能退回", false))
		case now == "live" && was != "live":
			out = append(out, issue("L41", id, "status", "已上線只能由上線操作設定", false))
		case inOrder(now) && !inOrder(was):
			out = append(out, issue("L42", id, "status", "須先下單凍版，才能標為"+StatusNames[now], false))
		}
	}
	for id, r := range before {
		if status(r) == "live" && after[id] == nil {
			out = append(out, issue("L43", id, "", "已上線的機櫃或設備不能刪除", false))
		}
	}
	return out
}

// Change is one field that differs from the order baseline.
type Change struct {
	ID      string `json:"id"`
	Field   string `json:"field"`
	Ordered any    `json:"ordered"`
	Actual  any    `json:"actual"`
}

var diffFields = []string{"name", "kind", "capacityU", "rackId", "startU", "heightU", "model", "serial", "cpuCores", "ramGiB", "diskGiB", "os", "gpu"}

// Diff compares one item with its order baseline. A nil baseline means the
// item was never ordered.
func Diff(id string, ordered, actual Row) []Change {
	if ordered == nil {
		return []Change{{ID: id, Field: "", Ordered: nil, Actual: "不在下單基準"}}
	}
	out := []Change{}
	for _, k := range diffFields {
		a, b := ordered[k], actual[k]
		if fmt.Sprint(a) != fmt.Sprint(b) {
			out = append(out, Change{ID: id, Field: k, Ordered: a, Actual: b})
		}
	}
	return out
}

// Item finds a rack or device by id.
func Item(d Document, id string) Row { return lifecycleRows(d)[id] }

func sorted(a []string) []string {
	order := map[string]int{"機位": 0, "型號": 1, "序號": 2}
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && order[a[j]] < order[a[j-1]]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
	return a
}
