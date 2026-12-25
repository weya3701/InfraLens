package model

import (
	"os"
	"testing"
)

func codes(a []Issue) map[string]bool {
	out := map[string]bool{}
	for _, i := range a {
		out[i.Code] = true
	}
	return out
}

func blockingCodes(a []Issue) map[string]bool {
	out := map[string]bool{}
	for _, i := range a {
		if !i.Warning {
			out[i.Code] = true
		}
	}
	return out
}

// plan turns the sample into a fresh plan: nothing ordered or installed.
func plan(t *testing.T) Document {
	d := sample(t)
	m := row(d["machine"])
	m["state"] = "planned"
	delete(m, "verifiedBy")
	delete(m, "verifiedAt")
	delete(m, "evidence")
	for _, r := range lifecycleRows(d) {
		r["status"] = "planned"
	}
	if r := Analyze(d); r.Invalid() {
		t.Fatal(r.Issues)
	}
	return d
}

func TestStatusMigration(t *testing.T) {
	b, err := os.ReadFile("testdata/legacy-v4.2.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := Decode(b)
	if err != nil || d["schemaVersion"] != SchemaVersion {
		t.Fatal(err, d["schemaVersion"])
	}
	if live, total := Progress(d); live != 4 || total != 4 {
		t.Fatalf("as-built 4.2 should be all live: %d/%d", live, total)
	}
	if r := Analyze(d); r.Invalid() {
		t.Fatal(r.Issues)
	}
	row(d["machine"])["state"] = "planned"
	for _, r := range lifecycleRows(d) {
		delete(r, "status")
	}
	downgrade43(d)
	d["schemaVersion"] = "4.2"
	if _, _, err := Upgrade(d); err != nil || status(Item(d, "h")) != "planned" {
		t.Fatal("planned 4.2 should become planned", err)
	}
}

func TestStatelessLifecycleRules(t *testing.T) {
	d := plan(t)
	Item(d, "h")["status"] = "installed"
	Item(d, "r1")["status"] = "ordered"
	if !blockingCodes(Analyze(d).Issues)["L01"] {
		t.Fatal("device installed in a rack that is not installed")
	}
	Item(d, "r1")["status"] = "installed"
	if Analyze(d).Invalid() {
		t.Fatal(Analyze(d).Issues)
	}
	m := row(d["machine"])
	m["state"], m["verifiedBy"], m["verifiedAt"], m["evidence"] = "asBuilt", "a", "2026-12-25T10:00:00+08:00", "x"
	if !blockingCodes(Analyze(d).Issues)["L02"] {
		t.Fatal("as-built with items that are not live")
	}
}

func TestOrder(t *testing.T) {
	d := plan(t)
	if !blockingCodes(CheckOrder(d, nil))["L11"] {
		t.Fatal("empty order")
	}
	if !blockingCodes(CheckOrder(d, []string{"nope"}))["L11"] {
		t.Fatal("unknown item")
	}
	items := []string{"r1", "h", "sw"}
	if got := CheckOrder(d, items); len(got) != 0 {
		t.Fatal(got)
	}
	ApplyOrder(d, items)
	if status(Item(d, "h")) != "ordered" || status(Item(d, "fw")) != "planned" {
		t.Fatal("order not applied")
	}
	if !blockingCodes(CheckOrder(d, []string{"h"}))["L12"] {
		t.Fatal("ordered twice")
	}
	get(d, "software", 0)["deployAfter"] = []any{"gate"}
	if !blockingCodes(CheckOrder(d, []string{"fw"}))["L10"] {
		t.Fatal("cycle must block order")
	}
}

func TestActivation(t *testing.T) {
	d := plan(t)
	ApplyOrder(d, []string{"r1", "h", "sw", "fw"})
	got := blockingCodes(CheckActivation(d, []string{"h"}))
	if !got["L23"] || !got["L24"] || !got["L25"] {
		t.Fatal("not installed, missing model/serial and rack not live", got)
	}
	for _, id := range []string{"r1", "h", "sw", "fw"} {
		Item(d, id)["status"] = "installed"
	}
	for _, id := range []string{"h", "sw", "fw"} {
		Item(d, id)["model"], Item(d, id)["serial"] = "M-"+id, "S-"+id
	}
	// First batch: rack and switch. Links from the switch to the host and
	// firewall are still pending, which only warns.
	batch := []string{"r1", "sw"}
	issues := CheckActivation(d, batch)
	if b := blockingCodes(issues); len(b) != 0 {
		t.Fatal(issues)
	}
	if !codes(issues)["L30"] {
		t.Fatal("link to a device that is not live should warn", issues)
	}
	// Software on the switch waiting for software on the host blocks.
	sw := Row{"id": "agent", "name": "Agent", "kind": "thirdParty", "version": "1", "deviceId": "sw", "runtime": "Docker", "resourceLabelIds": []any{}, "deployAfter": []any{"pg"}}
	d["software"] = append(list(d, "software"), sw)
	if !blockingCodes(CheckActivation(d, batch))["L26"] {
		t.Fatal("prerequisite on a device that is not live")
	}
	sw["deployAfter"] = []any{}

	if ApplyActivation(d, batch, Verification{"ops", "2026-12-25T10:00:00+08:00", "CHG-1"}) {
		t.Fatal("partial activation reported as complete")
	}
	if m := row(d["machine"]); m["state"] != "planned" || m["verifiedBy"] != nil {
		t.Fatal("partial activation must stay a plan", m)
	}
	if live, total := Progress(d); live != 2 || total != 4 {
		t.Fatal(live, total)
	}
	if !blockingCodes(CheckActivation(d, []string{"sw"}))["L22"] {
		t.Fatal("already live")
	}
	if b := blockingCodes(CheckActivation(d, nil)); len(b) != 0 {
		t.Fatal("empty batch is allowed", b)
	}
	if !ApplyActivation(d, []string{"h", "fw"}, Verification{"ops-2", "2026-12-26T10:00:00+08:00", "CHG-2"}) {
		t.Fatal("all live")
	}
	if m := row(d["machine"]); m["state"] != "asBuilt" || m["verifiedBy"] != "ops-2" || Analyze(d).Invalid() {
		t.Fatal("complete activation must be as-built", m, Analyze(d).Issues)
	}
}

func TestTransitions(t *testing.T) {
	prev := plan(t)
	Item(prev, "sw")["status"] = "live"
	Item(prev, "r1")["status"] = "ordered"
	next := plan(t)
	Item(next, "sw")["status"] = "planned"  // live → planned
	Item(next, "h")["status"] = "installed" // planned → installed
	Item(next, "fw")["status"] = "live"     // planned → live
	Item(next, "r1")["status"] = "delivered"
	got := blockingCodes(CheckTransitions(prev, next))
	if !got["L40"] || !got["L41"] || !got["L42"] || len(got) != 3 {
		t.Fatal(got)
	}
	devices := list(next, "devices")
	next["devices"] = devices[:1] // drops sw (live) and fw
	Item(next, "h")["status"] = "planned"
	if !blockingCodes(CheckTransitions(prev, next))["L43"] {
		t.Fatal("deleting a live device")
	}
}

func TestDiff(t *testing.T) {
	ordered := Row{"id": "h", "name": "APP-01", "model": "R650", "startU": 2}
	actual := Row{"id": "h", "name": "APP-01", "model": "R660", "startU": 2, "serial": "S1"}
	got := Diff("h", ordered, actual)
	if len(got) != 2 || got[0].Field != "model" || got[1].Field != "serial" {
		t.Fatal(got)
	}
	if got := Diff("x", nil, actual); len(got) != 1 {
		t.Fatal(got)
	}
}
