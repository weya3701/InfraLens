// InfraLens is an infrastructure editor. Without DATABASE_URL it is a stateless
// local tool; with it, /api/* stores machines and drafts in PostgreSQL and the
// service may be shared over HTTPS (see listen.go). It never reads
// user-supplied paths.
package main

import (
	"context"
	"crypto/tls"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/weya3701/InfraLens/internal/model"
	"go.yaml.in/yaml/v3"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"runtime"
	"strings"
	"syscall"
	"time"
)

//go:embed dist/app.js dist/app.css web/index.html examples/ACME-M01.yaml examples/template-full.yaml
//go:embed dist/swagger-ui-bundle.js dist/swagger-ui.css web/apidocs.html web/apidocs.js docs/openapi.yaml
var files embed.FS

// migrations is embedded so the service can tell which schema it was built for.
//
//go:embed infra/postgres/migrations/*.sql
var migrations embed.FS

// latestMigration returns the newest migration name, e.g. "0001_initial".
func latestMigration() string {
	entries, _ := migrations.ReadDir("infra/postgres/migrations")
	latest := ""
	for _, e := range entries {
		if name := strings.TrimSuffix(e.Name(), path.Ext(e.Name())); name > latest {
			latest = name
		}
	}
	return latest
}

const version = "1.4.0"

func handler(s site, api *dbAPI) http.Handler {
	if api != nil {
		api.site = s
	}
	apiHandler := api.handler()
	assets := map[string]string{"/": "web/index.html", "/app.js": "dist/app.js", "/app.css": "dist/app.css", "/sample": "examples/ACME-M01.yaml", "/template": "examples/template-full.yaml"}
	// The API documentation works in both modes and needs no sign-in; it
	// only describes the API. Swagger UI is embedded, never loaded from a CDN.
	docs := map[string][2]string{
		"/api/docs":                      {"web/apidocs.html", "text/html; charset=utf-8"},
		"/api/docs/init.js":              {"web/apidocs.js", "text/javascript; charset=utf-8"},
		"/api/docs/swagger-ui-bundle.js": {"dist/swagger-ui-bundle.js", "text/javascript; charset=utf-8"},
		"/api/docs/swagger-ui.css":       {"dist/swagger-ui.css", "text/css; charset=utf-8"},
		"/api/openapi.yaml":              {"docs/openapi.yaml", "application/yaml; charset=utf-8"},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data: blob:; base-uri 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if s.secure(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		if !s.allowed(r) {
			http.Error(w, "Forbidden", 403)
			return
		}
		if f, ok := docs[r.URL.Path]; ok && r.Method == "GET" {
			content, _ := files.ReadFile(f[0])
			w.Header().Set("Content-Type", f[1])
			w.Write(content)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if r.Method != "GET" && r.Header.Get("X-InfraLens") != "1" {
				http.Error(w, "Forbidden", 403)
				return
			}
			apiHandler.ServeHTTP(w, r)
			return
		}
		if f := assets[r.URL.Path]; f != "" && r.Method == "GET" {
			content, _ := files.ReadFile(f)
			w.Header().Set("Content-Type", map[string]string{"/": "text/html; charset=utf-8", "/app.js": "text/javascript; charset=utf-8", "/app.css": "text/css; charset=utf-8", "/sample": "text/plain; charset=utf-8", "/template": "text/plain; charset=utf-8"}[r.URL.Path])
			w.Write(content)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		out := json.NewEncoder(w)
		if r.URL.Path == "/schema" && r.Method == "GET" {
			out.Encode(map[string]any{"groups": model.Groups, "fields": model.Fields, "version": version, "format": model.SchemaVersion})
			return
		}
		if r.Method != "POST" || r.Header.Get("X-InfraLens") != "1" {
			http.NotFound(w, r)
			return
		}
		var d model.Document
		var err error
		var old bool
		r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		fail := func(msg string) { w.WriteHeader(400); out.Encode(map[string]string{"error": msg}) }
		switch r.URL.Path {
		case "/open":
			b, e := io.ReadAll(r.Body)
			if e != nil {
				fail("YAML 超過 4 MiB 或讀取失敗")
				return
			}
			d, old, err = model.Decode(b)
			if err != nil {
				fail(err.Error())
				return
			}
		case "/analyze":
			dec := json.NewDecoder(r.Body)
			dec.UseNumber()
			if dec.Decode(&d) != nil || dec.Decode(new(any)) != io.EOF {
				fail("文件格式錯誤或超過 4 MiB")
				return
			}
		default:
			http.NotFound(w, r)
			return
		}
		report := model.Analyze(d)
		result := map[string]any{"report": report, "legacy": old}
		if !report.Invalid() {
			b, e := yaml.Marshal(d)
			if e != nil || len(b) > 4<<20 {
				fail("YAML 序列化失敗或超過 4 MiB")
				return
			}
			result["doc"] = d
			result["yaml"] = string(b)
		}
		out.Encode(result)
	})
}
func main() {
	addr := flag.String("addr", "127.0.0.1:0", "IPv4 listen address; anything but loopback requires -tls-cert, -tls-key and -public-url")
	tlsCert := flag.String("tls-cert", os.Getenv("INFRALENS_TLS_CERT"), "TLS certificate chain PEM file (default $INFRALENS_TLS_CERT)")
	tlsKey := flag.String("tls-key", os.Getenv("INFRALENS_TLS_KEY"), "TLS private key PEM file (default $INFRALENS_TLS_KEY)")
	publicURL := flag.String("public-url", os.Getenv("INFRALENS_PUBLIC_URL"), "https:// address users open, directly or via a reverse proxy (default $INFRALENS_PUBLIC_URL)")
	headless := flag.Bool("no-open", false, "do not open browser")
	databaseURL := flag.String("database-url", os.Getenv("DATABASE_URL"), "PostgreSQL URL for infralens_app (default $DATABASE_URL); empty keeps offline mode")
	createAdmin := flag.String("create-admin", "", "create an admin account with this username, then exit (password from $INFRALENS_PASSWORD or prompt)")
	flag.Parse()
	if *createAdmin != "" {
		if err := runCreateAdmin(*databaseURL, *createAdmin); err != nil {
			log.Fatal(err)
		}
		return
	}
	cfg, err := parseListen(*addr, *tlsCert, *tlsKey, *publicURL)
	if err != nil {
		log.Fatal(err)
	}
	if cfg.publicURL != nil && *databaseURL == "" {
		log.Fatal("離線模式只供本機使用；設定公開網址時須同時設定 DATABASE_URL")
	}
	var tlsConfig *tls.Config
	if cfg.tls() {
		if tlsConfig, err = cfg.tlsConfig(); err != nil {
			log.Fatal(err)
		}
	}
	var api *dbAPI
	if *databaseURL != "" {
		a, st, err := openDatabase(*databaseURL, latestMigration())
		if err != nil {
			log.Fatal(err)
		}
		defer st.Close()
		api = a
	}
	tcp, e := net.ListenTCP("tcp4", cfg.addr)
	if e != nil {
		log.Fatal(e)
	}
	host := tcp.Addr().String()
	url := cfg.url(host)
	var listener net.Listener = tcp
	if tlsConfig != nil {
		listener = tls.NewListener(tcp, tlsConfig)
	}
	fmt.Println("InfraLens", version, url)
	if api != nil {
		fmt.Println("資料庫：已連線，結構版本", latestMigration())
	} else {
		fmt.Println("資料庫：未設定，使用離線模式")
	}
	if !*headless && cfg.addr.IP != nil && cfg.addr.IP.IsLoopback() {
		cmd := exec.Command("xdg-open", url)
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("open", url)
		case "windows":
			cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
		}
		go cmd.Run()
	}
	srv := http.Server{Handler: handler(cfg.site(host), api), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	// Ctrl+C or SIGTERM (infra/scripts/infralens.sh stop) lets in-flight
	// requests finish, then closes the database pool.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	fmt.Println("InfraLens 已停止")
}
