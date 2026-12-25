package main

import (
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// listenConfig is where the service listens and how browsers reach it.
//
//   - Loopback address: plain HTTP as before, or HTTPS with a certificate.
//   - Behind a reverse proxy on the same host: listen on loopback and set
//     publicURL to the proxy's https:// address, so its Host and Origin are
//     accepted and session cookies are marked Secure.
//   - Any other address: other computers connect directly, so a certificate,
//     its key and the https:// public URL are all required. There is no way
//     to serve passwords and session cookies over plain HTTP to the network.
type listenConfig struct {
	addr      *net.TCPAddr
	cert, key string
	publicURL *url.URL
}

func parseListen(addr, cert, key, public string) (listenConfig, error) {
	var c listenConfig
	a, err := net.ResolveTCPAddr("tcp4", addr)
	if err != nil || a.IP == nil && !strings.HasPrefix(addr, ":") {
		return c, errors.New("監聽位址格式錯誤，例如 127.0.0.1:8787 或 0.0.0.0:8443")
	}
	c.addr, c.cert, c.key = a, cert, key
	if (cert == "") != (key == "") {
		return c, errors.New("TLS 憑證與私鑰須同時設定（-tls-cert、-tls-key）")
	}
	if public != "" {
		u, err := url.Parse(public)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return c, errors.New("公開網址須為 https://主機名稱[:連接埠]，不可含路徑")
		}
		u.Host = strings.TrimSuffix(strings.ToLower(u.Host), ":443")
		u.Path = ""
		c.publicURL = u
	}
	if a.IP == nil || !a.IP.IsLoopback() {
		if cert == "" || c.publicURL == nil {
			return c, errors.New("監聽非本機位址時須設定 TLS 憑證、私鑰（-tls-cert、-tls-key）與公開網址（-public-url https://…）")
		}
	}
	return c, nil
}

func (c listenConfig) tls() bool { return c.cert != "" }

// tlsConfig loads the certificate once at startup; restart to rotate it.
func (c listenConfig) tlsConfig() (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair(c.cert, c.key)
	if err != nil {
		return nil, errors.New("無法讀取 TLS 憑證或私鑰：" + err.Error())
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}, nil
}

// site returns the hosts browsers may use once the listener is bound to
// local (the actual host:port).
func (c listenConfig) site(local string) site {
	scheme := "http"
	if c.tls() {
		scheme = "https"
	}
	s := site{origins: map[string]string{local: scheme + "://" + local}}
	if c.publicURL != nil {
		s.publicHost = c.publicURL.Host
		s.origins[s.publicHost] = "https://" + s.publicHost
	}
	return s
}

// url is the address to print and open in a browser.
func (c listenConfig) url(local string) string {
	if c.publicURL != nil {
		return c.publicURL.String()
	}
	return c.site(local).origins[local]
}

// site holds the Host headers the service answers and the Origin each must
// carry. Checking both blocks DNS rebinding and cross-site requests.
type site struct {
	origins    map[string]string
	publicHost string
}

func localSite(host string) site {
	return site{origins: map[string]string{host: "http://" + host}}
}

func (s site) allowed(r *http.Request) bool {
	want, ok := s.origins[strings.ToLower(r.Host)]
	if !ok {
		return false
	}
	origin := r.Header.Get("Origin")
	return origin == "" || origin == want
}

// secure reports whether the browser reached this request over HTTPS,
// directly or through the reverse proxy at the public URL.
func (s site) secure(r *http.Request) bool {
	return r.TLS != nil || s.publicHost != "" && strings.ToLower(r.Host) == s.publicHost
}
