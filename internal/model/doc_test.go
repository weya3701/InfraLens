package model

import (
	"fmt"
	"go.yaml.in/yaml/v3"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func sample(t *testing.T) Document {
	t.Helper()
	raw, e := os.ReadFile("../../examples/ACME-M01.yaml")
	if e != nil {
		t.Fatal(e)
	}
	d, old, e := Decode(raw)
	if e != nil || old {
		t.Fatal(e)
	}
	return d
}
func TestRoundTrip(t *testing.T) {
	d := sample(t)
	p := Analyze(d)
	if p.Invalid() || !reflect.DeepEqual(p.Stages, [][]string{{"pg", "redis"}, {"infer"}, {"gate"}}) || len(p.Sources) != 7 || len(p.Required["infer"]) != 4 {
		t.Fatal(p)
	}
	b, e := yaml.Marshal(d)
	if e != nil {
		t.Fatal(e)
	}
	d2, _, e := Decode(b)
	if e != nil || !reflect.DeepEqual(d, d2) {
		t.Fatal("round trip", e)
	}
	for _, g := range Groups {
		slices.Reverse(list(d, g))
	}
	if !reflect.DeepEqual(p, Analyze(d)) {
		t.Fatal("ordering changed the plan")
	}
}
func TestLegacy(t *testing.T) {
	b, _ := os.ReadFile("../../examples/legacy-v3.yaml")
	d, old, e := Decode(b)
	if e != nil || !old || row(d["machine"])["verifiedAt"] != nil || row(d["machine"])["state"] != "planned" {
		t.Fatal(e)
	}
	p := Analyze(d)
	if p.Invalid() || len(p.Stages) != 1 || len(p.Issues) < 6 {
		t.Fatal(p)
	}
}
func TestReject(t *testing.T) {
	for _, s := range []string{"---\na: x\n---\nb: x", "a: x\na: y", "x: &x [1]\ny: *x", "x: !include foo", "x: {<<: {a: b}}"} {
		if _, _, e := Decode([]byte(s)); e == nil {
			t.Error(s)
		}
	}
}
func get(d Document, g string, i int) Row { return row(list(d, g)[i]) }
func has(r Report, code string) bool {
	for _, a := range r.Issues {
		if a.Code == code && !a.Warning {
			return true
		}
	}
	return false
}
func TestValidation(t *testing.T) {
	cases := []struct {
		code, g string
		i       int
		k       string
		val     any
	}{
		{"V01", "devices", 0, "unknown", "x"}, {"V02", "links", 0, "id", "a0"}, {"V03", "devices", 0, "heightU", 6}, {"V04", "links", 1, "portB", "g1"}, {"V05", "networks", 0, "cidr", "10.30.0.0/24"}, {"V05", "addresses", 1, "ip", "127.0.0.1"}, {"V06", "services", 2, "port", 8080}, {"V07", "dependencies", 0, "targetId", "web"}, {"V08", "rules", 0, "src", "x"}, {"V09", "machine", 0, "verifiedAt", "2025-01-01"}, {"V10", "services", 0, "softwareId", "sw"}, {"V11", "repositories", 1, "base", "https://user:SECRET@localhost"}, {"V11", "artifacts", 0, "path", "../SECRET"}, {"V11", "artifacts", 0, "digest", "SECRET"}, {"V12", "software", 2, "enabledFeatures", []any{"fake"}}, {"V13", "software", 0, "deployAfter", []any{"pg"}}, {"V15", "software", 2, "healthCheck", Row{"type": "tcp", "serviceId": "web"}}, {"V16", "artifacts", 4, "target", "/models/obj.onnx"},
	}
	for _, a := range cases {
		t.Run(a.code, func(t *testing.T) {
			d := sample(t)
			r := row(d["machine"])
			if a.g != "machine" {
				r = get(d, a.g, a.i)
			}
			r[a.k] = a.val
			p := Analyze(d)
			if !has(p, a.code) || strings.Contains(fmt.Sprint(p), "SECRET") {
				t.Error(p)
			}
		})
	}
}
func TestApplicationAndDeploymentCycles(t *testing.T) {
	d := sample(t)
	d["dependencies"] = append(list(d, "dependencies"), Row{"id": "back", "sourceId": "db", "targetId": "api"})
	if p := Analyze(d); p.Invalid() || len(p.Stages) != 3 {
		t.Fatal(p)
	}
	get(d, "software", 0)["deployAfter"] = []any{"infer"}
	if !has(Analyze(d), "V09") {
		t.Fatal("cannot confirm a cycle")
	}
	row(d["machine"])["state"] = "planned"
	p := Analyze(d)
	if p.Invalid() || !has(p, "V14") || !slices.Equal(p.Blocked, []string{"gate"}) || len(p.Cycles) != 1 || len(p.Cycles[0]) != 3 || len(p.Stages) != 1 || !slices.Equal(p.Stages[0], []string{"redis"}) {
		t.Fatal(p)
	}
}
func TestSelectionAndResolution(t *testing.T) {
	d := sample(t)
	s := get(d, "software", 2)
	s["enabledFeatures"] = []any{"OCR"}
	get(d, "repositories", 0)["base"] = "example.org/project/"
	p := Analyze(d)
	if p.Sources["aGate"] != "example.org/project/edge/gateway:1.5" || slices.Contains(p.Required["infer"], "aDetect") || len(list(d, "artifacts")) != 7 {
		t.Fatal(p)
	}
	s["enabledFeatures"] = []any{"OCR", "Detect"}
	get(s, "features", 1)["resourceLabelIds"] = []any{"ocrModel"}
	if p := Analyze(d); p.Invalid() || len(p.Required["infer"]) != 3 {
		t.Fatal(p)
	}
	get(d, "services", 0)["port"] = 8443
	if p := Analyze(d); p.Invalid() || len(p.Issues) != 8 || get(d, "rules", 0)["port"] != 443 {
		t.Fatal(p)
	}
}

// label returns the deployment label with the given ID.
func label(d Document, id string) Row {
	for _, x := range list(d, "resourceLabels") {
		if Str(row(x), "id") == id {
			return row(x)
		}
	}
	return nil
}

// downgrade43 turns a 4.4 document back into the 4.3 shape: resources list
// their labels and each label belongs to the first device that carries it.
func downgrade43(d Document) Document {
	owner := map[string]string{}
	for _, x := range list(d, "devices") {
		dev := row(x)
		for _, id := range ids(dev, "resourceLabelIds") {
			if owner[id] == "" {
				owner[id] = Str(dev, "id")
			}
		}
		delete(dev, "resourceLabelIds")
	}
	byArtifact := map[string][]any{}
	for _, x := range list(d, "resourceLabels") {
		l := row(x)
		for _, a := range ids(l, "artifactIds") {
			byArtifact[a] = append(byArtifact[a], Str(l, "id"))
		}
		delete(l, "artifactIds")
		if owner[Str(l, "id")] != "" {
			l["deviceId"] = owner[Str(l, "id")]
		}
	}
	for _, x := range list(d, "artifacts") {
		a := row(x)
		a["resourceLabelIds"] = append([]any{}, byArtifact[Str(a, "id")]...)
	}
	d["schemaVersion"] = "4.3"
	return d
}

func TestResourceLabelLifecycle(t *testing.T) {
	d := sample(t)
	// A resource can be in multiple selected labels, but is required only once.
	label(d, "detectModel")["artifactIds"] = []any{"aDetect", "aOCR"}
	get(d, "software", 2)["enabledFeatures"] = []any{"OCR", "Detect"}
	p := Analyze(d)
	if p.Invalid() || len(p.Required["infer"]) != 4 {
		t.Fatal(p)
	}
	// Removing resources from labels keeps the installation, feature and label.
	label(d, "detectModel")["artifactIds"] = []any{}
	label(d, "ocrModel")["artifactIds"] = []any{}
	p = Analyze(d)
	if p.Invalid() || !slices.Equal(p.Required["infer"], []string{"aCfg", "aInfer"}) || len(list(d, "resourceLabels")) != 7 {
		t.Fatal(p)
	}
	missing := 0
	for _, issue := range p.Issues {
		if issue.Code == "V10" && issue.ID == "infer" && issue.Warning {
			missing++
		}
	}
	if missing != 2 || !slices.Equal(ids(get(d, "software", 2), "resourceLabelIds"), []string{"inferImage", "inferConfig"}) {
		t.Fatal("emptying labels changed requirements or lost missing-label warnings", p)
	}
	// Adding a replacement resource to the label resolves every installation
	// that selects it, without touching the installations.
	d["artifacts"] = append(list(d, "artifacts"), Row{
		"id": "newModel", "type": "model", "repositoryId": "models",
		"path": "replacement/model.onnx", "version": "5", "target": "/models/new.onnx",
	})
	label(d, "ocrModel")["artifactIds"] = []any{"newModel"}
	label(d, "detectModel")["artifactIds"] = []any{"newModel"}
	p = Analyze(d)
	if p.Invalid() || !slices.Equal(p.Required["infer"], []string{"aCfg", "aInfer", "newModel"}) {
		t.Fatal(p)
	}
	for _, issue := range p.Issues {
		if issue.Code == "V10" && issue.ID == "infer" {
			t.Fatal("replacement did not resolve label", issue)
		}
	}
	// A label can only list resources from the snapshot.
	label(d, "ocrModel")["artifactIds"] = []any{"ghost"}
	if p := Analyze(d); !p.Invalid() || !has(p, "V10") {
		t.Fatal("unknown resource accepted", p)
	}
	label(d, "ocrModel")["artifactIds"] = []any{"newModel"}
	// The label itself still has reference protection.
	d["resourceLabels"] = slices.DeleteFunc(list(d, "resourceLabels"), func(x any) bool { return Str(row(x), "id") == "ocrModel" })
	if p := Analyze(d); !p.Invalid() || !has(p, "V10") {
		t.Fatal("referenced label deletion should be rejected", p)
	}
}

func TestV43DeploymentLabelMigration(t *testing.T) {
	want := sample(t)
	d := downgrade43(sample(t))
	b, err := yaml.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "schemaVersion: \"4.3\"") {
		t.Fatal("downgrade helper did not produce 4.3")
	}
	got, old, err := Decode(b)
	if err != nil || old || got["schemaVersion"] != SchemaVersion {
		t.Fatal(err, got)
	}
	if !Legacy(d) || Legacy(got) {
		t.Fatal("Legacy should tell 4.3 from 4.4")
	}
	if p := Analyze(got); p.Invalid() || !reflect.DeepEqual(p.Required, Analyze(want).Required) {
		t.Fatal("migration changed resource matches", p)
	}
	for _, x := range list(got, "artifacts") {
		if _, exists := row(x)["resourceLabelIds"]; exists {
			t.Fatal("resources still list labels")
		}
	}
	for _, x := range list(got, "resourceLabels") {
		if _, exists := row(x)["deviceId"]; exists {
			t.Fatal("labels still belong to a device")
		}
	}
	if !slices.Contains(ids(Item(got, "h"), "resourceLabelIds"), "inferImage") {
		t.Fatal("label not attached to its former device")
	}
	// An unassigned 4.3 label becomes a machine label attached to no device.
	d = downgrade43(sample(t))
	d["resourceLabels"] = append(list(d, "resourceLabels"), Row{"id": "unused", "name": "Unused"})
	b, _ = yaml.Marshal(d)
	got, _, err = Decode(b)
	if err != nil || label(got, "unused") == nil || len(ids(label(got, "unused"), "artifactIds")) != 0 {
		t.Fatal("unassigned label", err)
	}
	// Reject mixed formats rather than overwrite user data.
	d = downgrade43(sample(t))
	get(d, "resourceLabels", 0)["artifactIds"] = []any{}
	b, _ = yaml.Marshal(d)
	if _, _, err := Decode(b); err == nil {
		t.Fatal("mixed 4.3/4.4 label format accepted")
	}
}

func TestCheckCatalog(t *testing.T) {
	d := sample(t)
	rows := func(g string) []Row {
		out := []Row{}
		for _, x := range list(d, g) {
			out = append(out, row(x))
		}
		return out
	}
	p := CheckCatalog(rows("repositories"), rows("artifacts"))
	if p.Invalid() || len(p.Sources) != 7 {
		t.Fatal(p)
	}
	bad := Row{"id": "x", "type": "image", "repositoryId": "nope", "path": "../a", "version": "1"}
	if p := CheckCatalog(rows("repositories"), append(rows("artifacts"), bad)); !p.Invalid() {
		t.Fatal("broken catalog entry accepted", p)
	}
	if p := CheckCatalog(rows("repositories"), append(rows("artifacts"), Row{"id": "reg", "type": "image", "repositoryId": "reg", "path": "a", "version": "1", "tag": "1"})); !has(p, "V02") {
		t.Fatal("IDs must be unique across repositories and artifacts", p)
	}
}

func TestV4ResourceLabelMigration(t *testing.T) {
	b, err := os.ReadFile("testdata/legacy-v4.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, old, err := Decode(b)
	if err != nil || old || d["schemaVersion"] != SchemaVersion || len(list(d, "resourceLabels")) != 7 {
		t.Fatal("migration", err, d)
	}
	if p := Analyze(d); p.Invalid() || !slices.Equal(p.Required["infer"], []string{"aCfg", "aDetect", "aInfer", "aOCR"}) {
		t.Fatal(p)
	}
	for _, s := range list(d, "software") {
		if _, exists := row(s)["artifactIds"]; exists {
			t.Fatal("old direct reference remains")
		}
	}
	encoded, err := yaml.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	reopened, _, err := Decode(encoded)
	if err != nil || !reflect.DeepEqual(d, reopened) {
		t.Fatal("migrated round trip", err)
	}
	// Generated label IDs cannot collide with existing document IDs.
	b = []byte(strings.Replace(string(b), "repositories:\n", "repositories:\n  - {id: resourceLabel1, type: http, base: https://example.com}\n", 1))
	d, _, err = Decode(b)
	if err != nil || Analyze(d).Invalid() {
		t.Fatal("migration ID collision", err)
	}
	// Reject mixed formats rather than overwrite user data.
	if _, _, err := Decode([]byte(strings.Replace(string(b), "artifacts:\n", "resourceLabels: []\nartifacts:\n", 1))); err == nil {
		t.Fatal("mixed format accepted")
	}
}

func TestDeviceLabelScope(t *testing.T) {
	detach := func(d Document, device, id string) {
		dev := Item(d, device)
		dev["resourceLabelIds"] = slices.DeleteFunc(dev["resourceLabelIds"].([]any), func(x any) bool { return x == id })
	}
	t.Run("base requirement", func(t *testing.T) {
		d := sample(t)
		detach(d, "h", "postgresImage")
		if p := Analyze(d); !p.Invalid() || !has(p, "V10") {
			t.Fatal("label not on the device accepted", p)
		}
	})
	t.Run("disabled feature requirement", func(t *testing.T) {
		d := sample(t)
		get(d, "software", 2)["enabledFeatures"] = []any{"OCR"}
		detach(d, "h", "detectModel")
		if p := Analyze(d); !p.Invalid() || !has(p, "V10") {
			t.Fatal("feature label not on the device accepted", p)
		}
	})
	t.Run("a label can be shared by devices", func(t *testing.T) {
		d := sample(t)
		Item(d, "sw")["resourceLabelIds"] = []any{"postgresImage"}
		if p := Analyze(d); p.Invalid() {
			t.Fatal(p)
		}
	})
	t.Run("all device kinds can have installations", func(t *testing.T) {
		for _, kind := range BuiltinKinds {
			d := sample(t)
			get(d, "devices", 0)["kind"] = kind
			if p := Analyze(d); p.Invalid() {
				t.Fatal(kind, p)
			}
		}
	})
	t.Run("label on no device", func(t *testing.T) {
		d := sample(t)
		d["resourceLabels"] = append(list(d, "resourceLabels"), Row{"id": "unused", "name": "Unused", "artifactIds": []any{}})
		p := Analyze(d)
		if p.Invalid() {
			t.Fatal(p)
		}
		for _, issue := range p.Issues {
			if issue.ID == "unused" && issue.Warning {
				return
			}
		}
		t.Fatal("unattached label was not surfaced", p)
	})
}

func TestDeviceLabelMigration(t *testing.T) {
	d := downgrade43(sample(t))
	d["schemaVersion"] = "4.1"
	for _, x := range list(d, "resourceLabels") {
		delete(row(x), "deviceId")
	}
	d["resourceLabels"] = append(list(d, "resourceLabels"), Row{"id": "unused", "name": "Unused"})
	d["devices"] = append(list(d, "devices"), Row{"id": "h2", "name": "APP-02", "kind": "switch"})
	second := Row{}
	for k, v := range get(d, "software", 2) {
		second[k] = v
	}
	second["id"], second["deviceId"], second["deployAfter"] = "infer2", "h2", []any{}
	second["enabledFeatures"] = []any{"OCR"} // Inactive feature requirements must migrate too.
	delete(second, "healthCheck")
	d["software"] = append(list(d, "software"), second)
	b, err := yaml.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	migrated, old, err := Decode(b)
	if err != nil || old || migrated["schemaVersion"] != SchemaVersion {
		t.Fatal(err, migrated)
	}
	p := Analyze(migrated)
	if p.Invalid() || !slices.Equal(p.Required["infer"], []string{"aCfg", "aDetect", "aInfer", "aOCR"}) || !slices.Equal(p.Required["infer2"], []string{"aCfg", "aInfer", "aOCR"}) {
		t.Fatal("migration changed resource matches", p)
	}
	// Each consuming device got its own label (4.2) and carries it (4.4).
	owners := map[string][]string{}
	for _, x := range list(migrated, "devices") {
		dev := row(x)
		for _, id := range ids(dev, "resourceLabelIds") {
			owners[id] = append(owners[id], Str(dev, "id"))
		}
	}
	if len(list(migrated, "resourceLabels")) != 12 || label(migrated, "unused") == nil || len(owners["unused"]) != 0 {
		t.Fatal("lost unassigned label or failed to split shared labels", owners)
	}
	for _, x := range list(migrated, "software") {
		s := row(x)
		refs := ids(s, "resourceLabelIds")
		for _, f := range list(s, "features") {
			refs = append(refs, ids(row(f), "resourceLabelIds")...)
		}
		for _, id := range refs {
			if !slices.Equal(owners[id], []string{Str(s, "deviceId")}) {
				t.Fatal("requirement belongs to another device", s, id, owners[id])
			}
		}
	}
	// Later edits to one device's label must not affect the other device.
	get(migrated, "resourceLabels", 0)["name"] = "Changed for APP-01"
	encoded, err := yaml.Marshal(migrated)
	if err != nil {
		t.Fatal(err)
	}
	reopened, _, err := Decode(encoded)
	if err != nil || !reflect.DeepEqual(migrated, reopened) {
		t.Fatal("4.4 round trip", err)
	}
	get(d, "resourceLabels", 0)["deviceId"] = "h"
	mixed, err := yaml.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Decode(mixed); err == nil {
		t.Fatal("mixed 4.1/device label format accepted")
	}
}

func TestCustomDeviceKinds(t *testing.T) {
	d := sample(t)
	// 未定義的類別會被拒絕
	Item(d, "sw")["kind"] = "storage"
	if p := Analyze(d); !p.Invalid() {
		t.Fatal("undefined kind accepted", p)
	}
	// 以基礎類型決定行為：storage 視為主機，會提醒補規格
	d["deviceKinds"] = []any{Row{"id": "storage", "name": "儲存設備", "base": "server"}}
	p := Analyze(d)
	if p.Invalid() || Base(d, "storage") != "server" {
		t.Fatal(p)
	}
	specs := 0
	for _, i := range p.Issues {
		if i.ID == "sw" && i.Code == "V03" && i.Warning {
			specs++
		}
	}
	if specs != 4 {
		t.Fatal("custom server kind should get spec reminders", p)
	}
	// 基礎類型為防火牆的自訂類別可作為防火牆規則的防火牆
	d["deviceKinds"] = []any{Row{"id": "storage", "name": "儲存設備", "base": "server"}, Row{"id": "waf", "name": "WAF", "base": "firewall"}}
	Item(d, "fw")["kind"] = "waf"
	if p := Analyze(d); p.Invalid() {
		t.Fatal("custom firewall kind should host rules", p)
	}
	d["deviceKinds"].([]any)[1].(Row)["base"] = "switch"
	if p := Analyze(d); !has(p, "V07") {
		t.Fatal("rules need a firewall-based kind", p)
	}
	// 內建「設備」及以它為基礎的類別：不提醒主機規格，也不能作為防火牆
	d["deviceKinds"] = []any{Row{"id": "robot", "name": "機械手臂", "base": "equipment"}}
	Item(d, "fw")["kind"] = "firewall"
	for _, kind := range []string{"equipment", "robot"} {
		Item(d, "sw")["kind"] = kind
		p := Analyze(d)
		if p.Invalid() || Base(d, kind) != "equipment" {
			t.Fatal(kind, p)
		}
		for _, i := range p.Issues {
			if i.ID == "sw" && i.Code == "V03" {
				t.Fatal("equipment should not get spec reminders", kind, i)
			}
		}
	}
	Item(d, "fw")["kind"] = "equipment"
	if p := Analyze(d); !has(p, "V07") {
		t.Fatal("equipment cannot host firewall rules", p)
	}
	// 類別識別碼不可與內建類別重複，欄位須完整
	for _, bad := range []Row{
		{"id": "server", "name": "x", "base": "server"},
		{"id": "equipment", "name": "x", "base": "server"},
		{"id": "x", "name": "x", "base": "router"},
		{"id": "x", "name": "", "base": "server"},
		{"id": "x", "name": "x", "base": "server", "extra": 1},
	} {
		d := sample(t)
		d["deviceKinds"] = []any{bad}
		if p := Analyze(d); !p.Invalid() {
			t.Fatal("bad kind accepted", bad, p)
		}
	}
	// 類別有獨立命名空間：與物件 ID 相同也可以
	d = sample(t)
	d["deviceKinds"] = []any{Row{"id": "h", "name": "同名", "base": "switch"}}
	if p := Analyze(d); p.Invalid() {
		t.Fatal("kind IDs should not collide with object IDs", p)
	}
	// 4.4 文件只需更新版本號；Legacy 仍只標記 4.4 以前的格式
	d = sample(t)
	d["schemaVersion"] = "4.4"
	if Legacy(d) {
		t.Fatal("4.4 is not legacy")
	}
	b, _ := yaml.Marshal(d)
	if got, _, err := Decode(b); err != nil || got["schemaVersion"] != SchemaVersion || Analyze(got).Invalid() {
		t.Fatal("4.4 → 4.5", err)
	}
	d["schemaVersion"] = "4.3"
	if !Legacy(d) {
		t.Fatal("4.3 is legacy")
	}
}
