package model

import (
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestPlan(t *testing.T) {
	p, ok := Plan(sample(t), "")
	if !ok {
		t.Fatal("sample rejected")
	}
	if want := [][]string{{"pg", "redis"}, {"infer"}, {"gate"}}; !reflect.DeepEqual(p.Stages, want) {
		t.Fatalf("stages %v", p.Stages)
	}
	var infer PlanSoftware
	for _, s := range p.Software {
		if s.ID == "infer" {
			infer = s
		}
	}
	if infer.Stage != 1 || infer.DeviceID != "h" || !reflect.DeepEqual(infer.DeployAfter, []string{"pg", "redis"}) {
		t.Fatalf("infer %+v", infer)
	}
	// Base labels plus enabled features (OCR, Detect), deduplicated.
	refs := map[string]string{}
	for _, a := range infer.Artifacts {
		refs[a.ID] = a.Ref
	}
	want := map[string]string{
		"aInfer":  "registry.example.com/ai/infer:2.3.1",
		"aCfg":    "https://git.example.com/ops/config.git",
		"aOCR":    "https://models.example.com/ocr/4.1/text.onnx",
		"aDetect": "https://models.example.com/detect/3.2/obj.onnx",
	}
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("artifacts %v", refs)
	}
	h := infer.HealthCheck
	if h == nil || h.URL != "http://10.30.0.11:8080/health" || h.ExpectedStatus != 200 {
		t.Fatalf("health %+v", h)
	}
	if len(infer.Services) != 1 || len(infer.Services[0].DependsOn) != 2 || infer.Services[0].DependsOn[0].Port != 5432 {
		t.Fatalf("services %+v", infer.Services)
	}
	strict := p.Strict()
	if len(strict) != 7 || strict[0].Code != "S02" {
		t.Fatalf("strict %+v", strict)
	}
	if len(p.Warnings) == 0 {
		t.Fatal("digest warnings missing")
	}
}

func TestPlanDeviceAndCycle(t *testing.T) {
	d := sample(t)
	p, _ := Plan(d, "sw")
	if len(p.Stages) != 0 || len(p.Software) != 0 {
		t.Fatalf("switch carries no software: %+v", p)
	}
	// Pinning every digest clears the strict check.
	for _, x := range list(d, "artifacts") {
		a := row(x)
		a["digest"] = "sha256:" + strings.Repeat("a", 64)
	}
	if p, _ := Plan(d, ""); len(p.Strict()) != 0 {
		t.Fatalf("strict %+v", p.Strict())
	}
	row(d["machine"])["state"] = "planned" // an as-built document may not hold a cycle
	for _, x := range list(d, "software") {
		if s := row(x); Str(s, "id") == "pg" {
			s["deployAfter"] = []any{"gate"}
		}
	}
	p, ok := Plan(d, "")
	if !ok || len(p.Cycles) != 1 || p.Strict()[0].Code != "S01" {
		t.Fatalf("cycle %+v", p)
	}
	if blockingCodes(CheckRelease(d))["L30"] != true {
		t.Fatal("release must refuse a cycle")
	}
}

func TestCheckRelease(t *testing.T) {
	issues := CheckRelease(sample(t))
	if len(blockingCodes(issues)) != 0 || !codes(issues)["V11"] {
		t.Fatalf("issues %+v", issues)
	}
	d := sample(t)
	d["software"] = []any{}
	d["services"], d["dependencies"], d["rules"] = []any{}, []any{}, []any{}
	if !blockingCodes(CheckRelease(d))["L31"] {
		t.Fatal("empty release accepted")
	}
}

func TestHostsAndAnsible(t *testing.T) {
	hosts, ok := Hosts(sample(t))
	if !ok || len(hosts) != 3 {
		t.Fatalf("hosts %+v", hosts)
	}
	h := hosts[0]
	if h.ID != "h" || h.Base != "server" || h.CPUCores != 16 || len(h.Addresses) != 2 || h.Addresses[1].Zone != "internal" ||
		!reflect.DeepEqual(h.Software, []string{"gate", "infer", "pg", "redis"}) {
		t.Fatalf("host %+v", h)
	}
	b, err := AnsibleInventory(hosts)
	if err != nil {
		t.Fatal(err)
	}
	var inv map[string]map[string]map[string]any // all → hosts|children → name → value
	if err := yaml.Unmarshal(b, &inv); err != nil {
		t.Fatal(err)
	}
	all := inv["all"]
	if all["hosts"]["h"].(map[string]any)["ansible_host"] != "10.20.0.11" {
		t.Fatalf("inventory %s", b)
	}
	if _, ok := all["children"]["software_infer"]; !ok {
		t.Fatalf("inventory %s", b)
	}
}
