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

func TestResourceLabelLifecycle(t *testing.T) {
	d := sample(t)
	// A resource can match multiple selected labels, but is required only once.
	get(d, "artifacts", 4)["resourceLabelIds"] = []any{"ocrModel", "detectModel"}
	p := Analyze(d)
	if p.Invalid() || len(p.Required["infer"]) != 4 {
		t.Fatal(p)
	}
	// Removing a resource keeps the installation, feature and label intact.
	d["artifacts"] = slices.Delete(list(d, "artifacts"), 4, 6)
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
	if missing != 2 || !slices.Equal(ids(get(d, "software", 2), "resourceLabelIds"), []string{"inferImage", "inferConfig"}) || !slices.Equal(ids(get(get(d, "software", 2), "features", 1), "resourceLabelIds"), []string{"detectModel"}) {
		t.Fatal("deletion changed requirements or lost missing-label warnings", p)
	}
	// Replacement IDs are independent of every installation's requirements.
	d["artifacts"] = append(list(d, "artifacts"), Row{
		"id": "newModel", "type": "model", "repositoryId": "models",
		"resourceLabelIds": []any{"ocrModel", "detectModel"},
		"path":             "replacement/model.onnx", "version": "5", "target": "/models/new.onnx",
	})
	p = Analyze(d)
	if p.Invalid() || !slices.Equal(p.Required["infer"], []string{"aCfg", "aInfer", "newModel"}) {
		t.Fatal(p)
	}
	for _, issue := range p.Issues {
		if issue.Code == "V10" && issue.ID == "infer" {
			t.Fatal("replacement did not resolve label", issue)
		}
	}
	// Multiple resources on one label are all included.
	d["artifacts"] = append(list(d, "artifacts"), Row{
		"id": "extraModel", "type": "model", "repositoryId": "models",
		"resourceLabelIds": []any{"ocrModel"},
		"path":             "extra/model.onnx", "version": "1", "target": "/models/extra.onnx",
	})
	if p := Analyze(d); p.Invalid() || len(p.Required["infer"]) != 4 {
		t.Fatal(p)
	}
	// The stable label itself still has reference protection.
	d["resourceLabels"] = slices.Delete(list(d, "resourceLabels"), 4, 5)
	if p := Analyze(d); !p.Invalid() || !has(p, "V10") {
		t.Fatal("referenced label deletion should be rejected", p)
	}
}

func TestV4ResourceLabelMigration(t *testing.T) {
	b, err := os.ReadFile("testdata/legacy-v4.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d, old, err := Decode(b)
	if err != nil || old || d["schemaVersion"] != "4.1" || len(list(d, "resourceLabels")) != 7 {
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
