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
	get(s, "features", 1)["artifactIds"] = []any{"aOCR"}
	if p := Analyze(d); p.Invalid() || len(p.Required["infer"]) != 3 {
		t.Fatal(p)
	}
	get(d, "services", 0)["port"] = 8443
	if p := Analyze(d); p.Invalid() || len(p.Issues) != 8 || get(d, "rules", 0)["port"] != 443 {
		t.Fatal(p)
	}
}
