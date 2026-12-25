package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseListen(t *testing.T) {
	for _, c := range []struct {
		addr, cert, key, public string
		ok                      bool
	}{
		{"127.0.0.1:0", "", "", "", true},
		{"127.0.0.1:8787", "", "", "https://infralens.example.com", true}, // 反向代理
		{"127.0.0.1:8443", "c.pem", "k.pem", "", true},                    // 本機 HTTPS
		{"0.0.0.0:8443", "c.pem", "k.pem", "https://infralens.example.com", true},
		{":8443", "c.pem", "k.pem", "https://infralens.example.com:8443", true},
		{"0.0.0.0:8787", "", "", "", false},                              // 非本機不能用 HTTP
		{"0.0.0.0:8787", "", "", "https://infralens.example.com", false}, // 非本機須自帶憑證
		{"0.0.0.0:8443", "c.pem", "k.pem", "", false},                    // 須有公開網址
		{":8443", "c.pem", "k.pem", "", false},
		{"127.0.0.1:8443", "c.pem", "", "", false},                        // 憑證與私鑰成對
		{"127.0.0.1:8787", "", "", "http://infralens.example.com", false}, // 公開網址須為 https
		{"127.0.0.1:8787", "", "", "https://infralens.example.com/app", false},
		{"127.0.0.1:8787", "", "", "https://u:p@infralens.example.com", false},
		{"bad", "", "", "", false},
	} {
		_, err := parseListen(c.addr, c.cert, c.key, c.public)
		if (err == nil) != c.ok {
			t.Errorf("%+v：%v", c, err)
		}
	}
	cfg, _ := parseListen("127.0.0.1:8787", "", "", "https://InfraLens.Example.com:443/")
	if got := cfg.url("127.0.0.1:8787"); got != "https://infralens.example.com" {
		t.Fatalf("公開網址應正規化：%s", got)
	}
}

func TestSiteChecks(t *testing.T) {
	cfg, _ := parseListen("127.0.0.1:8787", "", "", "https://infralens.example.com")
	s := cfg.site("127.0.0.1:8787")
	req := func(host, origin string) *http.Request {
		r := httptest.NewRequest("POST", "http://"+host+"/api/login", nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		return r
	}
	for _, c := range []struct {
		host, origin string
		ok, secure   bool
	}{
		{"127.0.0.1:8787", "", true, false},
		{"127.0.0.1:8787", "http://127.0.0.1:8787", true, false},
		{"infralens.example.com", "https://infralens.example.com", true, true},
		{"infralens.example.com", "", true, true},
		{"infralens.example.com", "http://infralens.example.com", false, true}, // 降級為 HTTP 的頁面
		{"infralens.example.com", "https://evil.example", false, true},
		{"evil.example", "https://evil.example", false, false}, // DNS rebinding
	} {
		r := req(c.host, c.origin)
		if s.allowed(r) != c.ok || s.secure(r) != c.secure {
			t.Errorf("%+v：allowed=%v secure=%v", c, s.allowed(r), s.secure(r))
		}
	}

	// 經由公開網址登入時，工作階段 Cookie 須標為 Secure 並啟用 HSTS
	api := &dbAPI{}
	h := handler(s, nil)
	api.site = s
	w := httptest.NewRecorder()
	api.setSessionCookie(w, req("infralens.example.com", ""), "token", 60)
	if c := w.Result().Cookies(); len(c) != 1 || !c[0].Secure {
		t.Fatalf("公開網址的 Cookie 應為 Secure：%+v", c)
	}
	w = httptest.NewRecorder()
	api.setSessionCookie(w, req("127.0.0.1:8787", ""), "token", 60)
	if c := w.Result().Cookies(); c[0].Secure {
		t.Fatal("本機 HTTP 的 Cookie 不應為 Secure")
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://infralens.example.com/api/status", nil))
	if w.Code != 200 || w.Header().Get("Strict-Transport-Security") == "" {
		t.Fatalf("公開網址應啟用 HSTS：%d %v", w.Code, w.Header())
	}
}

// TestTLSListener serves over a real TLS listener with a self-signed
// certificate, the way main does for a non-loopback address.
func TestTLSListener(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile, pool := selfSigned(t, dir)
	cfg, err := parseListen("127.0.0.1:0", certFile, keyFile, "https://localhost")
	if err != nil {
		t.Fatal(err)
	}
	tc, err := cfg.tlsConfig()
	if err != nil {
		t.Fatal(err)
	}
	tcp, err := net.ListenTCP("tcp4", cfg.addr)
	if err != nil {
		t.Fatal(err)
	}
	host := tcp.Addr().String()
	srv := &http.Server{Handler: handler(cfg.site(host), nil)}
	go srv.Serve(tls.NewListener(tcp, tc))
	defer srv.Close()

	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	res, err := client.Get("https://" + host + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || res.TLS == nil || res.Header.Get("Strict-Transport-Security") == "" {
		t.Fatalf("HTTPS 回應：%d %v", res.StatusCode, res.Header)
	}
	// 純 HTTP 只會得到 Go 的 400「Client sent an HTTP request to an HTTPS server」
	if res, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://" + host + "/api/status"); err == nil {
		res.Body.Close()
		if res.StatusCode != 400 {
			t.Fatalf("TLS 連接埠不應回應純 HTTP 的正常內容：%d", res.StatusCode)
		}
	}
	if _, err := parseListen("127.0.0.1:0", filepath.Join(dir, "missing.pem"), keyFile, ""); err != nil {
		t.Fatal(err)
	} else if _, err := (listenConfig{cert: filepath.Join(dir, "missing.pem"), key: keyFile}).tlsConfig(); err == nil {
		t.Fatal("找不到憑證應回報錯誤")
	}
}

func selfSigned(t *testing.T, dir string) (certFile, keyFile string, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "InfraLens test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600)
	cert, _ := x509.ParseCertificate(der)
	pool = x509.NewCertPool()
	pool.AddCert(cert)
	return
}
