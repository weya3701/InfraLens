package model

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The deployment views below are what pipelines read through /api/v1. They
// are derived from a document only; nothing here contacts hosts or sources.

// PlanIssue is an Issue with stable JSON names for external clients.
type PlanIssue struct {
	Code    string `json:"code"`
	ID      string `json:"id,omitempty"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

type PlanRepository struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Base string `json:"base"`
}

type PlanArtifact struct {
	ID         string         `json:"id"`
	Type       string         `json:"type"`
	Version    string         `json:"version"`
	Repository PlanRepository `json:"repository"`
	Path       string         `json:"path"`
	Tag        string         `json:"tag,omitempty"`
	Digest     string         `json:"digest,omitempty"`
	Revision   string         `json:"revision,omitempty"`
	Target     string         `json:"target,omitempty"`
	// Ref is what a client fetches: an OCI reference (digest preferred over
	// tag), an HTTPS URL, or the Git repository URL (use Revision and Path).
	Ref string `json:"ref"`
}

type PlanAddress struct {
	ID          string `json:"id"`
	IP          string `json:"ip"`
	PortID      string `json:"portId"`
	PortName    string `json:"portName"`
	NetworkID   string `json:"networkId"`
	NetworkName string `json:"networkName"`
	Zone        string `json:"zone"`
	CIDR        string `json:"cidr"`
	Gateway     string `json:"gateway,omitempty"`
	VLANID      int    `json:"vlanId,omitempty"`
}

type PlanService struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Port     int    `json:"port"`
	IP       string `json:"ip"`
	// DependsOn lists the services this one calls, resolved to addresses.
	DependsOn []PlanEndpoint `json:"dependsOn"`
}

type PlanEndpoint struct {
	ServiceID  string `json:"serviceId"`
	SoftwareID string `json:"softwareId"`
	Protocol   string `json:"protocol"`
	IP         string `json:"ip"`
	Port       int    `json:"port"`
}

type PlanHealth struct {
	Type           string `json:"type"`
	ServiceID      string `json:"serviceId,omitempty"`
	Host           string `json:"host,omitempty"`
	Port           int    `json:"port,omitempty"`
	Scheme         string `json:"scheme,omitempty"`
	Path           string `json:"path,omitempty"`
	ExpectedStatus int    `json:"expectedStatus,omitempty"`
	URL            string `json:"url,omitempty"`
	Expectation    string `json:"expectation,omitempty"`
}

type PlanSoftware struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	Kind            string         `json:"kind"`
	Version         string         `json:"version"`
	Runtime         string         `json:"runtime"`
	Stage           int            `json:"stage"`
	DeviceID        string         `json:"deviceId"`
	DeployAfter     []string       `json:"deployAfter"`
	EnabledFeatures []string       `json:"enabledFeatures"`
	Artifacts       []PlanArtifact `json:"artifacts"`
	Services        []PlanService  `json:"services"`
	HealthCheck     *PlanHealth    `json:"healthCheck"`
}

// DeployPlan lists software stage by stage. Software in one stage only waits
// on earlier stages, so a pipeline may deploy a stage in parallel.
type DeployPlan struct {
	Stages   [][]string     `json:"stages"`
	Software []PlanSoftware `json:"software"`
	Cycles   [][]string     `json:"cycles"`
	Blocked  []string       `json:"blocked"`
	Warnings []PlanIssue    `json:"warnings"`
}

type PlanHost struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Kind      string        `json:"kind"`
	Base      string        `json:"base"`
	Status    string        `json:"status"`
	OS        string        `json:"os,omitempty"`
	CPUCores  int           `json:"cpuCores,omitempty"`
	RAMGiB    int           `json:"ramGiB,omitempty"`
	DiskGiB   int           `json:"diskGiB,omitempty"`
	GPU       string        `json:"gpu,omitempty"`
	Model     string        `json:"model,omitempty"`
	Serial    string        `json:"serial,omitempty"`
	RackID    string        `json:"rackId,omitempty"`
	Addresses []PlanAddress `json:"addresses"`
	Software  []string      `json:"software"`
}

// deployView holds a document already analyzed, indexed for the views.
type deployView struct {
	doc    Document
	report Report
	byID   map[string]Row
	kinds  map[string]string
}

func newDeployView(d Document) (*deployView, bool) {
	report := Analyze(d) // also normalizes numbers
	if report.Invalid() {
		return nil, false
	}
	v := &deployView{doc: d, report: report, byID: map[string]Row{}, kinds: map[string]string{}}
	for _, g := range Groups {
		for _, x := range list(d, g) {
			if r := row(x); r != nil {
				v.byID[Str(r, "id")] = r
			}
		}
	}
	for _, k := range BuiltinKinds {
		v.kinds[k] = k
	}
	for _, x := range list(d, "deviceKinds") {
		if r := row(x); r != nil {
			v.kinds[Str(r, "id")] = Str(r, "base")
		}
	}
	return v, true
}

func (v *deployView) rows(g string) []Row {
	out := []Row{}
	for _, x := range list(v.doc, g) {
		if r := row(x); r != nil {
			out = append(out, r)
		}
	}
	return out
}

func (v *deployView) address(a Row) PlanAddress {
	port := v.byID[Str(a, "portId")]
	net := v.byID[Str(a, "networkId")]
	return PlanAddress{
		ID: Str(a, "id"), IP: Str(a, "ip"), PortID: Str(port, "id"), PortName: Str(port, "name"),
		NetworkID: Str(net, "id"), NetworkName: Str(net, "name"), Zone: Str(net, "zone"),
		CIDR: Str(net, "cidr"), Gateway: Str(net, "gateway"), VLANID: num(net, "vlanId"),
	}
}

func (v *deployView) artifact(id string) PlanArtifact {
	a := v.byID[id]
	repo := v.byID[Str(a, "repositoryId")]
	out := PlanArtifact{
		ID: id, Type: Str(a, "type"), Version: Str(a, "version"),
		Repository: PlanRepository{ID: Str(repo, "id"), Type: Str(repo, "type"), Base: Str(repo, "base")},
		Path:       Str(a, "path"), Tag: Str(a, "tag"), Digest: Str(a, "digest"),
		Revision: Str(a, "revision"), Target: Str(a, "target"),
	}
	base := strings.TrimSuffix(out.Repository.Base, "/")
	switch out.Repository.Type {
	case "oci":
		out.Ref = base + "/" + out.Path
		if out.Digest != "" {
			out.Ref += "@" + out.Digest
		} else {
			out.Ref += ":" + out.Tag
		}
	case "git":
		out.Ref = base
	default:
		out.Ref = base + "/" + out.Path
	}
	return out
}

func (v *deployView) endpoint(svc Row) PlanEndpoint {
	return PlanEndpoint{
		ServiceID: Str(svc, "id"), SoftwareID: Str(svc, "softwareId"), Protocol: Str(svc, "protocol"),
		IP: Str(v.byID[Str(svc, "addressId")], "ip"), Port: num(svc, "port"),
	}
}

func (v *deployView) health(h Row) *PlanHealth {
	if h == nil {
		return nil
	}
	out := &PlanHealth{Type: Str(h, "type"), Expectation: Str(h, "expectation")}
	if svc := v.byID[Str(h, "serviceId")]; svc != nil && out.Type != "manual" {
		ep := v.endpoint(svc)
		out.ServiceID, out.Host, out.Port = ep.ServiceID, ep.IP, ep.Port
	}
	if out.Type == "http" {
		out.Scheme, out.Path, out.ExpectedStatus = Str(h, "scheme"), Str(h, "path"), num(h, "expectedStatus")
		host := out.Host
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		out.URL = out.Scheme + "://" + host + ":" + strconv.Itoa(out.Port) + out.Path
	}
	return out
}

func issues(in []Issue) []PlanIssue {
	out := []PlanIssue{}
	for _, i := range in {
		out = append(out, PlanIssue{Code: i.Code, ID: i.ID, Path: i.Path, Message: i.Message})
	}
	return out
}

// Plan builds the deployment plan. With device set, only that device's
// software is listed and empty stages are dropped; deployAfter may then name
// software on other devices. It reports false for an invalid document.
func Plan(d Document, device string) (DeployPlan, bool) {
	v, ok := newDeployView(d)
	if !ok {
		return DeployPlan{}, false
	}
	calls := map[string][]PlanEndpoint{}
	for _, dep := range v.rows("dependencies") {
		if target := v.byID[Str(dep, "targetId")]; target != nil {
			calls[Str(dep, "sourceId")] = append(calls[Str(dep, "sourceId")], v.endpoint(target))
		}
	}
	services := map[string][]PlanService{}
	for _, svc := range v.rows("services") {
		ep := v.endpoint(svc)
		deps := calls[ep.ServiceID]
		if deps == nil {
			deps = []PlanEndpoint{}
		}
		services[ep.SoftwareID] = append(services[ep.SoftwareID], PlanService{
			ID: ep.ServiceID, Name: Str(svc, "name"), Protocol: ep.Protocol, Port: ep.Port, IP: ep.IP, DependsOn: deps,
		})
	}
	plan := DeployPlan{Stages: [][]string{}, Software: []PlanSoftware{}, Cycles: v.report.Cycles, Blocked: v.report.Blocked}
	if plan.Cycles == nil {
		plan.Cycles = [][]string{}
	}
	if plan.Blocked == nil {
		plan.Blocked = []string{}
	}
	listed := map[string]bool{}
	for _, layer := range v.report.Stages {
		stage := []string{}
		for _, id := range layer {
			s := v.byID[id]
			if device != "" && Str(s, "deviceId") != device {
				continue
			}
			arts := []PlanArtifact{}
			for _, a := range v.report.Required[id] {
				arts = append(arts, v.artifact(a))
			}
			svcs := services[id]
			if svcs == nil {
				svcs = []PlanService{}
			}
			plan.Software = append(plan.Software, PlanSoftware{
				ID: id, Name: Str(s, "name"), Kind: Str(s, "kind"), Version: Str(s, "version"),
				Runtime: Str(s, "runtime"), Stage: len(plan.Stages), DeviceID: Str(s, "deviceId"),
				DeployAfter: ids(s, "deployAfter"), EnabledFeatures: ids(s, "enabledFeatures"),
				Artifacts: arts, Services: svcs, HealthCheck: v.health(row(s["healthCheck"])),
			})
			listed[id] = true
			stage = append(stage, id)
		}
		if len(stage) > 0 {
			plan.Stages = append(plan.Stages, stage)
		}
	}
	warnings := []Issue{}
	for _, i := range v.report.Issues {
		if !i.Warning || device != "" && v.byID[i.ID] != nil && !v.relevant(i.ID, device, listed) {
			continue
		}
		warnings = append(warnings, i)
	}
	plan.Warnings = issues(warnings)
	return plan, true
}

// relevant reports whether an object with a warning matters to the software
// listed for one device: the software itself, or a resource it needs.
func (v *deployView) relevant(id, device string, listed map[string]bool) bool {
	if listed[id] {
		return true
	}
	for sw := range listed {
		for _, a := range v.report.Required[sw] {
			if a == id || Str(v.byID[a], "repositoryId") == id {
				return true
			}
		}
	}
	for _, s := range v.rows("software") {
		if listed[Str(s, "id")] && slices.Contains(ids(s, "resourceLabelIds"), id) {
			return true
		}
	}
	return id == device
}

// Strict lists what a pipeline that refuses to guess would reject: cycles,
// software blocked by them, and resources without a pinned digest.
func (p DeployPlan) Strict() []PlanIssue {
	out := []PlanIssue{}
	for _, c := range p.Cycles {
		out = append(out, PlanIssue{Code: "S01", ID: c[0], Path: "deployAfter", Message: "部署循環 " + strings.Join(c, " → ")})
	}
	for _, id := range p.Blocked {
		out = append(out, PlanIssue{Code: "S01", ID: id, Path: "deployAfter", Message: "受部署循環阻擋"})
	}
	seen := map[string]bool{}
	for _, s := range p.Software {
		for _, a := range s.Artifacts {
			if a.Digest == "" && !seen[a.ID] {
				seen[a.ID] = true
				out = append(out, PlanIssue{Code: "S02", ID: a.ID, Path: "digest", Message: "未鎖定 digest"})
			}
		}
	}
	return out
}

// Hosts lists every device with its addresses and the software it carries.
func Hosts(d Document) ([]PlanHost, bool) {
	v, ok := newDeployView(d)
	if !ok {
		return nil, false
	}
	addrs := map[string][]PlanAddress{}
	for _, a := range v.rows("addresses") {
		dev := Str(v.byID[Str(a, "portId")], "deviceId")
		addrs[dev] = append(addrs[dev], v.address(a))
	}
	soft := map[string][]string{}
	for _, s := range v.rows("software") {
		soft[Str(s, "deviceId")] = append(soft[Str(s, "deviceId")], Str(s, "id"))
	}
	out := []PlanHost{}
	for _, r := range v.rows("devices") {
		id := Str(r, "id")
		h := PlanHost{
			ID: id, Name: Str(r, "name"), Kind: Str(r, "kind"), Base: v.kinds[Str(r, "kind")], Status: Str(r, "status"),
			OS: Str(r, "os"), CPUCores: num(r, "cpuCores"), RAMGiB: num(r, "ramGiB"), DiskGiB: num(r, "diskGiB"),
			GPU: Str(r, "gpu"), Model: Str(r, "model"), Serial: Str(r, "serial"), RackID: Str(r, "rackId"),
			Addresses: addrs[id], Software: soft[id],
		}
		if h.Addresses == nil {
			h.Addresses = []PlanAddress{}
		}
		if h.Software == nil {
			h.Software = []string{}
		}
		sort.Strings(h.Software)
		out = append(out, h)
	}
	return out, true
}

var ansibleUnsafe = regexp.MustCompile(`[^A-Za-z0-9_]`)

func ansibleGroup(prefix, id string) string { return prefix + ansibleUnsafe.ReplaceAllString(id, "_") }

// AnsibleInventory renders hosts as a YAML inventory. Hosts are grouped by
// kind (kind_<id>) and by installed software (software_<id>). The document
// does not mark a management address, so ansible_host is the device's first
// address; every address is also listed in infralens_addresses.
func AnsibleInventory(hosts []PlanHost) ([]byte, error) {
	all := map[string]any{}
	children := map[string]map[string]any{}
	add := func(group, host string) {
		if children[group] == nil {
			children[group] = map[string]any{"hosts": map[string]any{}}
		}
		children[group]["hosts"].(map[string]any)[host] = map[string]any{}
	}
	members := map[string]any{}
	for _, h := range hosts {
		vars := map[string]any{
			"infralens_id": h.ID, "infralens_name": h.Name, "infralens_kind": h.Kind,
			"infralens_base": h.Base, "infralens_status": h.Status, "infralens_software": h.Software,
		}
		if len(h.Addresses) > 0 {
			vars["ansible_host"] = h.Addresses[0].IP
		}
		list := []map[string]any{}
		for _, a := range h.Addresses {
			list = append(list, map[string]any{"ip": a.IP, "network": a.NetworkID, "zone": a.Zone, "port": a.PortName})
		}
		vars["infralens_addresses"] = list
		if h.OS != "" {
			vars["infralens_os"] = h.OS
		}
		members[h.ID] = vars
		add(ansibleGroup("kind_", h.Kind), h.ID)
		for _, s := range h.Software {
			add(ansibleGroup("software_", s), h.ID)
		}
	}
	all["hosts"] = members
	groups := map[string]any{}
	for k, v := range children {
		groups[k] = v
	}
	all["children"] = groups
	return yaml.Marshal(map[string]any{"all": all})
}
