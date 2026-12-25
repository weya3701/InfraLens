package model

import (
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

func prefix(s string) netip.Prefix {
	if ip, err := netip.ParseAddr(s); err == nil && ip.Is4() {
		return netip.PrefixFrom(ip, 32)
	}
	p, err := netip.ParsePrefix(s)
	if err != nil || !p.Addr().Is4() || p != p.Masked() {
		return netip.Prefix{}
	}
	return p
}
func (c *checker) ref(r Row, key string) Row { return c.byID[Str(r, key)] }
func (c *checker) addr(s Row) string         { return Str(c.ref(s, "addressId"), "ip") }
func (c *checker) infrastructure() {
	m := row(c.doc["machine"])
	if Str(m, "state") == "asBuilt" {
		for _, k := range []string{"verifiedBy", "evidence"} {
			if Str(m, k) == "" {
				c.bad("V09", m, k, "現況需要核對紀錄")
			}
		}
		if _, err := time.Parse(time.RFC3339, Str(m, "verifiedAt")); err != nil {
			c.bad("V09", m, "verifiedAt", "請提供含時區的 RFC3339 時間")
		}
	}
	mounts := map[string][]Row{}
	for _, d := range c.tables["devices"] {
		if Str(d, "kind") == "server" {
			for _, k := range []string{"cpuCores", "ramGiB", "diskGiB", "os"} {
				if d[k] == nil {
					c.warn("V03", d, k, "規格待補")
				}
			}
		}
		rack := Str(d, "rackId")
		u, h := num(d, "startU"), num(d, "heightU")
		if rack == "" && u == 0 && h == 0 {
			continue
		}
		if rack == "" || u == 0 || h == 0 {
			c.bad("V03", d, "rackId", "請同時提供機櫃、起始位置與高度")
			continue
		}
		cap := num(c.byID[rack], "capacityU")
		if u+h-1 > cap {
			c.bad("V03", d, "startU", "超出機櫃容量")
		}
		mounts[rack] = append(mounts[rack], d)
	}
	for rack, a := range mounts {
		sort.Slice(a, func(i, j int) bool { return num(a[i], "startU") < num(a[j], "startU") })
		for i, d := range a {
			start, h := num(d, "startU"), num(d, "heightU")
			end, space := 0, 0
			hit := ""
			for j, b := range a {
				if i == j {
					continue
				}
				u := num(b, "startU")
				last := u + num(b, "heightU") - 1
				if u < start+h && last >= start {
					hit = Str(b, "name")
				}
				space = max(space, u-1-end)
				end = max(end, last)
			}
			space = max(space, num(c.byID[rack], "capacityU")-end)
			if hit != "" {
				msg := "與 " + hit + " 機位重疊"
				if space < h {
					msg += fmt.Sprintf("，最大連續空位 %dU，無法安裝 %dU", space, h)
				}
				c.bad("V03", d, "startU", msg)
			}
		}
	}
	used := map[string]string{}
	unique := func(r Row, key, val, code, msg string) {
		if prev := used[val]; prev != "" {
			c.bad(code, r, key, msg+" ("+prev+")")
		}
		used[val] = Str(r, "id")
	}
	for _, p := range c.tables["ports"] {
		unique(p, "name", "port/"+Str(p, "deviceId")+"/"+Str(p, "name"), "V04", "同設備埠名重複")
	}
	for _, l := range c.tables["links"] {
		for _, k := range []string{"portA", "portB"} {
			unique(l, k, "link/"+Str(l, k), "V04", Str(c.ref(l, k), "name")+" 已接線")
		}
	}
	nets := map[string]netip.Prefix{}
	for _, n := range c.tables["networks"] {
		p := prefix(Str(n, "cidr"))
		if !p.IsValid() || !strings.Contains(Str(n, "cidr"), "/") {
			c.bad("V05", n, "cidr", "請填 IPv4 網段 CIDR")
		}
		for id, q := range nets {
			if p.Overlaps(q) {
				c.bad("V05", n, "cidr", "網段重疊 "+id)
			}
		}
		nets[Str(n, "id")] = p
		if s := Str(n, "gateway"); s != "" {
			ip, _ := netip.ParseAddr(s)
			if !p.Contains(ip) {
				c.bad("V05", n, "gateway", "閘道不在網段內")
			}
		}
	}
	for _, a := range c.tables["addresses"] {
		s := Str(a, "ip")
		ip, _ := netip.ParseAddr(s)
		if !nets[Str(a, "networkId")].Contains(ip) {
			c.bad("V05", a, "ip", "請填指定網段內的 IPv4")
		}
		unique(a, "ip", "ip/"+s, "V05", "IP 重複")
	}
	for _, s := range c.tables["services"] {
		if Str(c.ref(s, "softwareId"), "deviceId") != Str(c.ref(c.ref(s, "addressId"), "portId"), "deviceId") {
			c.bad("V06", s, "addressId", "服務位址不屬於安裝設備")
		}
		if num(s, "port") > 65535 {
			c.bad("V08", s, "port", "超過 65535")
		}
		unique(s, "port", fmt.Sprintf("bind/%s/%s/%d", c.addr(s), Str(s, "protocol"), num(s, "port")), "V06", "端點重複")
	}
	for _, d := range c.tables["dependencies"] {
		s, t := Str(d, "sourceId"), Str(d, "targetId")
		if s == t {
			c.bad("V07", d, "targetId", "服務不能指向自身")
		}
		unique(d, "targetId", "dep/"+s+"/"+t, "V07", "重複呼叫")
	}
	for _, r := range c.tables["rules"] {
		if Str(c.ref(r, "firewallId"), "kind") != "firewall" {
			c.bad("V07", r, "firewallId", "請選防火牆")
		}
		for _, k := range []string{"src", "dst"} {
			if !prefix(Str(r, k)).IsValid() {
				c.bad("V08", r, k, "請填 IPv4 或 CIDR")
			}
		}
		if num(r, "port") > 65535 {
			c.bad("V08", r, "port", "超過 65535")
		}
		if s := c.ref(r, "serviceId"); s != nil {
			ip, _ := netip.ParseAddr(c.addr(s))
			if !prefix(Str(r, "dst")).Contains(ip) || r["port"] != s["port"] || r["protocol"] != s["protocol"] {
				c.warn("V08", r, "serviceId", "規則與服務目的位址、埠或協定不符")
			}
		}
	}
}

var digest = regexp.MustCompile("^sha256:[0-9a-f]{64}$")
var tag = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$")
var imagePath = regexp.MustCompile("^[a-z0-9]+(([._]|__|-+|/)[a-z0-9]+)*$")

func clean(s string) bool {
	return !strings.ContainsAny(s, "?#@%\\ \t\r\n") && path.Clean(s) == s && s != "." && s != ".." && !strings.HasPrefix(s, "../") && !strings.HasPrefix(s, "/../")
}
func validBase(kind, base string) bool {
	raw := strings.TrimSuffix(base, "/")
	if kind == "oci" {
		raw = "https://" + raw
	}
	u, e := url.Parse(raw)
	return e == nil && u.Hostname() != "" && u.User == nil && u.Scheme == "https" && !strings.ContainsAny(raw, "?#@%\\ \r\n\t") && (u.Path == "" || clean(u.Path)) && (kind != "oci" || u.Path == "" || imagePath.MatchString(u.Path[1:]))
}
func (c *checker) resources() {
	attached := map[string]bool{}
	for _, d := range c.tables["devices"] {
		for _, label := range ids(d, "resourceLabelIds") {
			attached[label] = true
		}
	}
	for _, label := range c.tables["resourceLabels"] {
		if !attached[Str(label, "id")] {
			c.warn("V10", label, "id", "部署標籤尚未掛到任何設備")
		}
	}
	c.catalog()
	c.software()
}

// catalog checks repositories and artifacts, the part of a document that
// mirrors the central resource catalog, and computes each resource's source.
func (c *checker) catalog() {
	for _, r := range c.tables["repositories"] {
		if !validBase(Str(r, "type"), Str(r, "base")) {
			c.bad("V11", r, "base", "請填 OCI 主機或 HTTPS 來源，不可含憑證、參數或相對路徑")
		}
	}
	for _, a := range c.tables["artifacts"] {
		bad := func(k string) { c.bad("V11", a, k, "資源必填欄位缺漏、格式或來源類型不符") }
		r := c.ref(a, "repositoryId")
		kind := Str(r, "type")
		p := Str(a, "path")
		t := Str(a, "tag")
		rev := Str(a, "revision")
		d := Str(a, "digest")
		target := Str(a, "target")
		if !clean(p) || strings.HasPrefix(p, "/") || strings.Contains(p, ":") {
			bad("path")
		}
		if d != "" && !digest.MatchString(d) {
			bad("digest")
		}
		if target != "" && (!clean(target) || target == "/") {
			bad("target")
		}
		if d == "" {
			c.warn("V11", a, "digest", "未鎖定 digest，來源可能變動")
		}
		base := strings.TrimSuffix(Str(r, "base"), "/")
		src := base + "/" + p
		if kind == "oci" {
			if Str(a, "type") != "image" {
				bad("type")
			}
			if !imagePath.MatchString(p) {
				bad("path")
			}
			if (t == "" && d == "") || (t != "" && !tag.MatchString(t)) {
				bad("tag")
			}
			if rev != "" {
				bad("revision")
			}
			if d != "" {
				src += "@" + d
			} else {
				src += ":" + t
			}
		} else {
			if Str(a, "type") == "image" {
				bad("type")
			}
			if t != "" {
				bad("tag")
			}
			if target == "" {
				bad("target")
			}
			if kind == "git" {
				if !clean(rev) || strings.HasPrefix(rev, "/") || strings.Contains(rev, ":") {
					bad("revision")
				}
				src = base + "  ·  revision " + rev + "  ·  " + p
			} else if rev != "" {
				bad("revision")
			}
		}
		c.Sources[Str(a, "id")] = src
	}
}

func (c *checker) software() {
	byLabel := map[string][]string{}
	for _, label := range c.tables["resourceLabels"] {
		byLabel[Str(label, "id")] = ids(label, "artifactIds")
	}
	for _, s := range c.tables["software"] {
		id := Str(s, "id")
		if slices.Contains(ids(s, "deployAfter"), id) {
			c.bad("V13", s, "deployAfter", "不可等待自己")
		}
		features := map[string][]string{}
		for _, x := range list(s, "features") {
			f := row(x)
			features[Str(f, "key")] = ids(f, "resourceLabelIds")
		}
		if len(features) > 0 && s["enabledFeatures"] == nil {
			c.warn("V12", s, "enabledFeatures", "待確認啟用功能")
		}
		labels := ids(s, "resourceLabelIds")
		for _, key := range ids(s, "enabledFeatures") {
			a, ok := features[key]
			if !ok {
				c.bad("V12", s, "enabledFeatures", "未定義的功能 "+key)
			}
			labels = append(labels, a...)
		}
		sort.Strings(labels)
		labels = slices.Compact(labels)
		required := []string{}
		for _, label := range labels {
			matches := byLabel[label]
			if len(matches) == 0 {
				c.warn("V10", s, "resourceLabelIds", "部署標籤「"+Str(c.byID[label], "name")+"」尚無部署資源")
			}
			required = append(required, matches...)
		}
		sort.Strings(required)
		required = slices.Compact(required)
		c.Required[id] = required
		if len(labels) == 0 {
			c.warn("V10", s, "resourceLabelIds", "部署標籤待補")
		}
		targets := map[string]string{}
		for _, k := range required {
			t := Str(c.byID[k], "target")
			if t == "" || !clean(t) {
				continue
			}
			if v := targets[t]; v != "" {
				c.bad("V16", s, "resourceLabelIds", v+" 與 "+k+" 目的路徑衝突 "+t)
			}
			targets[t] = k
		}
		h := row(s["healthCheck"])
		if h == nil {
			c.warn("V15", s, "healthCheck", "核對方式待補")
			continue
		}
		valid := false
		if Str(h, "type") == "manual" {
			valid = Str(h, "expectation") != ""
		} else {
			svc := c.ref(h, "serviceId")
			valid = Str(svc, "softwareId") == id && Str(svc, "protocol") == "tcp"
			if Str(h, "type") == "http" {
				p := Str(h, "path")
				status := num(h, "expectedStatus")
				valid = valid && Str(h, "scheme") != "" && strings.HasPrefix(p, "/") && clean(p) && status >= 100 && status <= 599
			}
		}
		if !valid {
			c.bad("V15", s, "healthCheck", "核對端點須屬於此安裝，請檢查協定、路徑與預期結果")
		}
	}
}
