// Package model contains the offline file contract. It never contacts repositories.
package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go.yaml.in/yaml/v3"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// SchemaVersion is the document format this build writes.
const SchemaVersion = "4.5"

type Row = map[string]any
type Document = map[string]any

// Fields are shared with the metadata editor. ? makes a field optional,
// @ denotes a typed reference, * a set, and | an enumeration.
var Fields = map[string]string{
	"machine":        "customer id state:planned|asBuilt ownerTeam verifiedBy? verifiedAt? evidence?",
	"racks":          "name capacityU:int status:planned|ordered|delivered|installed|live",
	"devices":        "name kind:deviceKind status:planned|ordered|delivered|installed|live rackId?:@racks startU?:int heightU?:int cpuCores?:int ramGiB?:int diskGiB?:int os? gpu? model? serial? resourceLabelIds?:*resourceLabels",
	"ports":          "name deviceId:@devices mac? speedMbps?:int",
	"links":          "portA:@ports portB:@ports",
	"networks":       "name zone:external|dmz|internal cidr vlanId?:int gateway?",
	"addresses":      "portId:@ports networkId:@networks ip",
	"software":       "name kind:inHouse|thirdParty version deviceId:@devices runtime resourceLabelIds:*resourceLabels features?:features enabledFeatures?:*keys deployAfter:*software healthCheck?:health",
	"services":       "name softwareId:@software addressId:@addresses protocol:tcp|udp port:int",
	"dependencies":   "sourceId:@services targetId:@services",
	"rules":          "firewallId:@devices src dst protocol:tcp|udp port:int action:allow|deny purpose serviceId?:@services",
	"repositories":   "type:oci|http|git base",
	"resourceLabels": "name artifactIds:*artifacts",
	"artifacts":      "type:image|model|binary|config repositoryId:@repositories path version tag? revision? digest? target?",
	"health":         "type:tcp|http|manual serviceId?:@services scheme?:http|https path? expectedStatus?:int expectation?",
	"features":       "key resourceLabelIds:*resourceLabels",
	"deviceKinds":    "id name base:server|switch|firewall|equipment",
}

// BuiltinKinds are the device kinds every document knows. Other kinds are
// defined by admins and carried in the document's deviceKinds snapshot; each
// behaves like its base kind (spec reminders, firewall rules, icons).
// equipment covers anything that is not IT gear, such as a robot arm.
var BuiltinKinds = []string{"server", "switch", "firewall", "equipment"}
var Groups = []string{"racks", "devices", "ports", "links", "networks", "addresses", "software", "services", "dependencies", "rules", "repositories", "resourceLabels", "artifacts"}

func init() {
	for _, k := range Groups {
		Fields[k] = "id " + Fields[k] + " ownerTeam? limitation? reference?"
		if k != "rules" {
			Fields[k] += " purpose?"
		}
	}
}
func Str(r Row, k string) string { v, _ := r[k].(string); return v }
func list(r Row, k string) []any { v, _ := r[k].([]any); return v }
func row(v any) Row              { r, _ := v.(Row); return r }
func num(r Row, k string) int    { v, _ := r[k].(int); return v }
func ids(r Row, k string) []string {
	out := []string{}
	for _, x := range list(r, k) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
func validNode(n *yaml.Node, depth int) bool {
	if depth > 15 || n.Kind == yaml.AliasNode || n.Anchor != "" || n.Style&yaml.TaggedStyle != 0 || n.Tag == "!!merge" {
		return false
	}
	for _, c := range n.Content {
		if !validNode(c, depth+1) {
			return false
		}
	}
	return true
}

// Decode accepts exactly one document. A v3 migration never infers deployAfter.
func Decode(data []byte) (Document, bool, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var n yaml.Node
	if dec.Decode(&n) != nil || !validNode(&n, 0) || dec.Decode(&yaml.Node{}) != io.EOF {
		return nil, false, fmt.Errorf("請使用單份 YAML，不支援錨點、別名、標記或過深的巢狀資料")
	}
	var d Document
	if err := n.Decode(&d); err != nil || d == nil {
		return nil, false, fmt.Errorf("無法解析 YAML，請檢查欄位、縮排與重複鍵")
	}
	return Upgrade(d)
}

// Upgrade migrates a decoded document (from YAML or stored JSON) to the
// current format in place. Stored revisions are upgraded only when read.
// The bool reports a 3.0 conversion that needs manual review.
func Upgrade(d Document) (Document, bool, error) {
	old := d["schemaVersion"] == "3.0"
	if old {
		for _, k := range []string{"repositories", "artifacts"} {
			if _, ok := d[k]; ok {
				return nil, false, fmt.Errorf("舊檔已有 %s，無法安全轉換", k)
			}
			d[k] = []any{}
		}
		d["schemaVersion"] = "4.0"
		m := row(d["machine"])
		if m == nil {
			return nil, false, fmt.Errorf("缺少 machine")
		}
		m["state"] = "planned"
		for _, k := range []string{"verifiedAt", "verifiedBy", "evidence"} {
			delete(m, k)
		}
		for _, a := range list(d, "software") {
			if r := row(a); r != nil {
				for _, k := range []string{"artifactIds", "deployAfter"} {
					if _, ok := r[k]; ok {
						return nil, false, fmt.Errorf("舊檔欄位衝突 %s", k)
					}
					r[k] = []any{}
				}
			}
		}
	}
	if d["schemaVersion"] == "4.0" {
		if err := migrateResourceLabels(d); err != nil {
			return nil, false, err
		}
	}
	if d["schemaVersion"] == "4.1" {
		if err := migrateDeviceLabels(d); err != nil {
			return nil, false, err
		}
	}
	if d["schemaVersion"] == "4.2" {
		migrateStatus(d)
	}
	if d["schemaVersion"] == "4.3" {
		if err := migrateDeploymentLabels(d); err != nil {
			return nil, false, err
		}
	}
	if d["schemaVersion"] == "4.4" {
		// 4.5 adds the optional deviceKinds snapshot; nothing to convert.
		d["schemaVersion"] = "4.5"
	}
	return d, old, nil
}

// Legacy reports whether a stored or submitted document predates the central
// resource catalog (4.4), so its embedded resources must be imported.
func Legacy(d Document) bool {
	v, _ := d["schemaVersion"].(string)
	major, minor, _ := strings.Cut(v, ".")
	m, _ := strconv.Atoi(minor)
	return major < "4" || major == "4" && m < 4
}

// 4.3 → 4.4: resources move to the central catalog. A label now lists its
// resources instead of each resource listing its labels, belongs to the
// machine rather than one device, and devices carry the labels they use.
// The embedded repositories and artifacts stay as the resource snapshot.
func migrateDeploymentLabels(d Document) error {
	members := map[string][]any{}
	for _, x := range list(d, "artifacts") {
		a := row(x)
		if a == nil {
			continue
		}
		for _, label := range ids(a, "resourceLabelIds") {
			members[label] = append(members[label], Str(a, "id"))
		}
		delete(a, "resourceLabelIds")
	}
	devices := map[string]Row{}
	for _, x := range list(d, "devices") {
		if r := row(x); r != nil {
			devices[Str(r, "id")] = r
		}
	}
	for _, x := range list(d, "resourceLabels") {
		label := row(x)
		if label == nil {
			return fmt.Errorf("舊檔資源標籤格式錯誤")
		}
		if _, exists := label["artifactIds"]; exists {
			return fmt.Errorf("4.3 舊檔標籤已有 artifactIds，無法安全轉換")
		}
		id := Str(label, "id")
		label["artifactIds"] = append([]any{}, members[id]...)
		if dev := devices[Str(label, "deviceId")]; dev != nil {
			refs, _ := dev["resourceLabelIds"].([]any)
			dev["resourceLabelIds"] = append(refs, id)
		}
		delete(label, "deviceId")
	}
	d["schemaVersion"] = "4.4"
	return nil
}

// Keep resource matching intact while giving each consuming device its own
// label. Unused legacy labels remain unassigned until the user chooses a device.
func migrateDeviceLabels(d Document) error {
	used := map[string]bool{}
	for _, g := range Groups {
		for _, x := range list(d, g) {
			used[Str(row(x), "id")] = true
		}
	}
	users := map[string]map[string]bool{}
	for _, x := range list(d, "software") {
		s := row(x)
		refs := ids(s, "resourceLabelIds")
		for _, f := range list(s, "features") {
			refs = append(refs, ids(row(f), "resourceLabelIds")...)
		}
		for _, label := range refs {
			if users[label] == nil {
				users[label] = map[string]bool{}
			}
			users[label][Str(s, "deviceId")] = true
		}
	}
	labels := []any{}
	assignments := map[string]map[string]string{}
	for _, x := range list(d, "resourceLabels") {
		label := row(x)
		if label == nil {
			return fmt.Errorf("舊檔資源標籤格式錯誤")
		}
		if _, exists := label["deviceId"]; exists {
			return fmt.Errorf("4.1 舊檔標籤已有 deviceId，無法安全轉換")
		}
		id := Str(label, "id")
		devices := []string{}
		for device := range users[id] {
			devices = append(devices, device)
		}
		sort.Strings(devices)
		assignments[id] = map[string]string{}
		if len(devices) == 0 {
			labels = append(labels, label)
		}
		for i, device := range devices {
			copy := Row{}
			for k, v := range label {
				copy[k] = v
			}
			key := id
			if i > 0 {
				n := len(labels) + 1
				key = fmt.Sprintf("deviceLabel%d", n)
				for used[key] {
					n++
					key = fmt.Sprintf("deviceLabel%d", n)
				}
				used[key] = true
			}
			copy["id"], copy["deviceId"] = key, device
			labels = append(labels, copy)
			assignments[id][device] = key
		}
	}
	remap := func(r Row, device string, all bool) {
		if _, ok := r["resourceLabelIds"].([]any); !ok {
			return // Leave malformed input for the regular validator.
		}
		refs := []any{}
		for _, x := range list(r, "resourceLabelIds") {
			id, ok := x.(string)
			if !ok {
				refs = append(refs, x)
				continue
			}
			if all && len(assignments[id]) > 0 {
				keys := []string{}
				for _, key := range assignments[id] {
					keys = append(keys, key)
				}
				sort.Strings(keys)
				for _, key := range keys {
					refs = append(refs, key)
				}
			} else if key := assignments[id][device]; key != "" {
				refs = append(refs, key)
			} else {
				refs = append(refs, id)
			}
		}
		r["resourceLabelIds"] = refs
	}
	for _, x := range list(d, "software") {
		s := row(x)
		remap(s, Str(s, "deviceId"), false)
		for _, f := range list(s, "features") {
			remap(row(f), Str(s, "deviceId"), false)
		}
	}
	for _, x := range list(d, "artifacts") {
		remap(row(x), "", true)
	}
	d["resourceLabels"], d["schemaVersion"] = labels, "4.2"
	return nil
}

// Each old resource gets a stable label. Preserve dangling requirements as labels
// too, so removing a resource never removes the installation's declared need.
func migrateResourceLabels(d Document) error {
	if _, exists := d["resourceLabels"]; exists {
		return fmt.Errorf("4.0 舊檔已有 resourceLabels，無法安全轉換")
	}
	used := map[string]bool{"machine": true, "__proto__": true, "constructor": true}
	for _, g := range Groups {
		for _, x := range list(d, g) {
			used[Str(row(x), "id")] = true
		}
	}
	labels := []any{}
	byResource := map[string]string{}
	labelFor := func(id string) string {
		if label, ok := byResource[id]; ok {
			return label
		}
		n := len(labels) + 1
		key := fmt.Sprintf("resourceLabel%d", n)
		for used[key] {
			n++
			key = fmt.Sprintf("resourceLabel%d", n)
		}
		used[key] = true
		labels = append(labels, Row{"id": key, "name": id})
		byResource[id] = key
		return key
	}
	for _, x := range list(d, "artifacts") {
		a := row(x)
		if a == nil {
			continue
		}
		if _, exists := a["resourceLabelIds"]; exists {
			return fmt.Errorf("4.0 舊檔欄位衝突 resourceLabelIds")
		}
		a["resourceLabelIds"] = []any{labelFor(Str(a, "id"))}
	}
	convert := func(r Row) error {
		if _, exists := r["resourceLabelIds"]; exists {
			return fmt.Errorf("4.0 舊檔欄位衝突 resourceLabelIds")
		}
		refs, ok := r["artifactIds"].([]any)
		if !ok {
			return fmt.Errorf("舊檔 artifactIds 須為陣列")
		}
		out := []any{}
		for _, x := range refs {
			id, ok := x.(string)
			if !ok || !identifier.MatchString(id) {
				return fmt.Errorf("舊檔資源引用格式錯誤")
			}
			out = append(out, labelFor(id))
		}
		delete(r, "artifactIds")
		r["resourceLabelIds"] = out
		return nil
	}
	for _, x := range list(d, "software") {
		s := row(x)
		if s == nil {
			return fmt.Errorf("舊檔軟體格式錯誤")
		}
		if err := convert(s); err != nil {
			return err
		}
		for _, x := range list(s, "features") {
			f := row(x)
			if f == nil {
				return fmt.Errorf("舊檔功能格式錯誤")
			}
			if err := convert(f); err != nil {
				return err
			}
		}
	}
	d["resourceLabels"] = labels
	d["schemaVersion"] = "4.1"
	return nil
}

type Issue struct {
	Code, ID, Path, Message string
	Warning                 bool
}
type Report struct {
	Issues   []Issue
	Stages   [][]string
	Cycles   [][]string
	Blocked  []string
	Required map[string][]string
	Sources  map[string]string
}

func (r Report) Invalid() bool {
	for _, e := range r.Issues {
		if !e.Warning && e.Code != "V14" {
			return true
		}
	}
	return false
}

type checker struct {
	Report
	doc    Document
	tables map[string][]Row
	byID   map[string]Row
	groups map[string]string
	kinds  map[string]string // device kind → base kind
}

// deviceKinds validates the optional custom kind snapshot. Kind IDs have
// their own namespace, separate from object IDs.
func (c *checker) deviceKinds() {
	c.kinds = map[string]string{}
	for _, k := range BuiltinKinds {
		c.kinds[k] = k
	}
	x, present := c.doc["deviceKinds"]
	if !present {
		return
	}
	a, ok := x.([]any)
	if !ok {
		c.bad("V01", nil, "deviceKinds", "須為集合，無資料時可省略")
		return
	}
	for i, item := range a {
		r := row(item)
		id := Str(r, "id")
		if r == nil || !ValidID(id) || c.kinds[id] != "" {
			c.bad("V02", nil, fmt.Sprintf("deviceKinds[%d].id", i), "設備類別識別碼須為唯一的英數代號，且不可與內建類別相同")
			continue
		}
		c.validateFields(r, r, "deviceKinds", "")
		c.kinds[id] = Str(r, "base")
	}
}

// Base returns the built-in kind a device kind behaves like, or "" when the
// document does not define it.
func Base(d Document, kind string) string {
	c := newChecker(d)
	c.deviceKinds()
	return c.kinds[kind]
}

func (c *checker) base(device Row) string { return c.kinds[Str(device, "kind")] }

func (c *checker) issue(code string, r Row, key, msg string, warning bool) {
	id := Str(r, "id")
	if !identifier.MatchString(id) {
		id = ""
	}
	if r != nil && c.doc["machine"] != nil && Str(row(c.doc["machine"]), "id") == Str(r, "id") && r["customer"] != nil {
		id = "machine"
	}
	if strings.ContainsAny(msg, "@?#") || strings.Contains(msg, "://") {
		msg = "欄位含無效值，內容已隱藏"
	}
	c.Issues = append(c.Issues, Issue{code, id, key, msg, warning})
}
func (c *checker) bad(code string, r Row, key, msg string)  { c.issue(code, r, key, msg, false) }
func (c *checker) warn(code string, r Row, key, msg string) { c.issue(code, r, key, msg, true) }

var identifier = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,99}$")

func newChecker(d Document) *checker {
	c := &checker{doc: d, tables: map[string][]Row{}, byID: map[string]Row{}, groups: map[string]string{}}
	c.Sources = map[string]string{}
	c.Required = map[string][]string{}
	c.Issues = []Issue{}
	c.Stages = [][]string{}
	return c
}

// register indexes one collection by ID; IDs are unique across collections.
func (c *checker) register(g string) {
	if _, ok := c.doc[g].([]any); !ok {
		c.bad("V01", nil, g, "須為集合，無資料時填 []")
	}
	for i, x := range list(c.doc, g) {
		r := row(x)
		id := Str(r, "id")
		if !identifier.MatchString(id) || c.groups[id] != "" || id == "machine" || id == "__proto__" || id == "constructor" {
			c.bad("V02", r, fmt.Sprintf("%s[%d].id", g, i), "ID 須為唯一的英數代號，可用 . - _")
			continue
		}
		c.tables[g] = append(c.tables[g], r)
		c.byID[id] = r
		c.groups[id] = g
	}
}

// ValidID reports whether id is a valid object or catalog identifier.
func ValidID(id string) bool {
	return identifier.MatchString(id) && id != "machine" && id != "__proto__" && id != "constructor"
}

// CatalogGroups are the collections managed in the central resource catalog.
var CatalogGroups = []string{"repositories", "artifacts"}

// CheckCatalog validates central catalog entries with the same field, source
// and path rules as a document. Report.Sources holds each artifact's source.
func CheckCatalog(repositories, artifacts []Row) Report {
	d := Document{}
	for g, rows := range map[string][]Row{"repositories": repositories, "artifacts": artifacts} {
		a := make([]any, len(rows))
		for i, r := range rows {
			a[i] = r
		}
		d[g] = a
	}
	c := newChecker(d)
	for _, g := range CatalogGroups {
		c.register(g)
	}
	for _, g := range CatalogGroups {
		for _, r := range c.tables[g] {
			c.validateFields(r, r, g, "")
		}
	}
	if !c.Invalid() {
		c.catalog()
	}
	return c.Report
}

func Analyze(d Document) Report {
	c := newChecker(d)
	if d["schemaVersion"] != SchemaVersion {
		c.bad("V01", nil, "schemaVersion", "只接受 "+SchemaVersion+"，舊檔請由開啟 YAML 升級")
	}
	allowed := map[string]bool{"machine": true, "schemaVersion": true, "deviceKinds": true}
	for _, g := range Groups {
		allowed[g] = true
		c.register(g)
	}
	c.deviceKinds()
	for k := range d {
		if !allowed[k] {
			c.bad("V01", nil, k, "未知的根層欄位")
		}
	}
	m := row(d["machine"])
	if m == nil {
		c.bad("V01", nil, "machine", "缺少機台資料")
	} else {
		c.validateFields(m, m, "machine", "")
	}
	for _, g := range Groups {
		for _, r := range c.tables[g] {
			c.validateFields(r, r, g, "")
		}
	}
	if !c.Invalid() {
		c.infrastructure()
		c.resources()
		c.plan()
		c.lifecycle()
	}
	if c.Invalid() {
		c.Sources = map[string]string{}
	}
	sort.SliceStable(c.Issues, func(i, j int) bool {
		a, b := c.Issues[i], c.Issues[j]
		if a.Warning != b.Warning {
			return !a.Warning
		}
		return a.ID+a.Path+a.Code < b.ID+b.Path+b.Code
	})
	return c.Report
}

var sensitive = regexp.MustCompile("(?i)(://[^/ ]+@|[?&](token|apikey|api_key|password|secret|access_token)=|-----BEGIN [A-Z ]*PRIVATE KEY-----|^(bearer |password[:=]|token[:=]|javascript:|<script))")

func (c *checker) validateFields(parent, r Row, group, prefix string) {
	known := map[string]bool{}
	for _, def := range strings.Fields(Fields[group]) {
		field, t, _ := strings.Cut(def, ":")
		key := strings.TrimSuffix(field, "?")
		known[key] = true
		path := prefix + key
		x, ok := r[key]
		if !ok && field != key {
			continue
		}
		if x == nil && group == "devices" && (key == "cpuCores" || key == "diskGiB" || key == "ramGiB" || key == "os") {
			continue
		}
		err := func(msg string) {
			code := "V01"
			if group == "health" || t == "health" {
				code = "V15"
			}
			if key == "port" {
				code = "V08"
			}
			if group == "artifacts" && key == "path" || group == "repositories" && key == "base" {
				code = "V11"
			}
			c.bad(code, parent, path, msg)
		}
		s := Str(r, key)
		if sensitive.MatchString(s) {
			code := "V11"
			if group == "health" {
				code = "V15"
			}
			c.bad(code, parent, path, "請移除疑似機密或指令")
			continue
		}
		switch {
		case t == "int":
			// JSON is decoded using UseNumber. Restrict integers to a safe UI range.
			if a, yes := x.(json.Number); yes {
				n, e := a.Int64()
				if e == nil && n > 0 && n <= 2147483647 {
					r[key] = int(n)
				}
			}
			if num(r, key) < 1 || num(r, key) > 2147483647 {
				err("須為正整數")
			}
		case t == "health":
			if h := row(x); h != nil {
				c.validateFields(parent, h, t, path+".")
			} else {
				err("須為檢查物件")
			}
		case t == "features" || strings.HasPrefix(t, "*"):
			a, yes := x.([]any)
			if !yes {
				err("須為陣列")
				continue
			}
			seen := map[string]bool{}
			for i, item := range a {
				val, _ := item.(string)
				if t == "features" {
					ft := row(item)
					if ft == nil {
						err("功能格式錯誤")
						continue
					}
					val = Str(ft, "key")
					c.validateFields(parent, ft, t, fmt.Sprintf("%s[%d].", path, i))
				} else if t != "*keys" && c.groups[val] != t[1:] {
					code := "V10"
					if key == "deployAfter" {
						code = "V13"
					}
					c.bad(code, parent, path, "引用不存在或類型錯誤："+val)
				} else if t == "*resourceLabels" && c.groups[Str(parent, "id")] == "software" && !slices.Contains(ids(c.byID[Str(parent, "deviceId")], "resourceLabelIds"), val) {
					c.bad("V10", parent, path, "部署標籤未掛在此設備："+Str(c.byID[val], "name"))
				}
				if val == "" || seen[val] {
					code := "V12"
					if key == "deployAfter" {
						code = "V13"
					}
					c.bad(code, parent, path, "空白或重複項目："+val)
				}
				seen[val] = true
			}
		case t == "deviceKind":
			if c.kinds[s] == "" {
				c.bad("V01", parent, path, "未知的設備類別："+s)
			}
		case strings.HasPrefix(t, "@"):
			if c.groups[s] != t[1:] {
				code := "V02"
				if group == "artifacts" || key == "serviceId" || key == "softwareId" {
					code = "V10"
				}
				c.bad(code, parent, path, "找不到對應的 "+t[1:]+"："+s)
			}
		default:
			if strings.TrimSpace(s) == "" {
				err("請填入非空白文字")
			} else if t != "" && !strings.Contains("|"+t+"|", "|"+s+"|") || t != "" && strings.Contains(s, "|") {
				err("允許值 " + t)
			}
		}
	}
	for k := range r {
		if !known[k] {
			c.bad("V01", parent, prefix+k, "未知欄位")
		}
	}
}
