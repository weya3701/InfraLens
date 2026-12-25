// InfraLens is a local, stateless editor. It never reads user-supplied paths.
package main

import (
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/weya3701/InfraLens/internal/model"
	"go.yaml.in/yaml/v3"
	"io"
	"log"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"time"
)

//go:embed dist/app.js dist/app.css web/index.html examples/ACME-M01.yaml
var files embed.FS

const version = "0.1.0"

func handler(host string) http.Handler {
	assets := map[string]string{"/": "web/index.html", "/app.js": "dist/app.js", "/app.css": "dist/app.css", "/sample": "examples/ACME-M01.yaml"}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data: blob:; base-uri 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if origin := r.Header.Get("Origin"); r.Host != host || origin != "" && origin != "http://"+host {
			http.Error(w, "Forbidden", 403)
			return
		}
		if f := assets[r.URL.Path]; f != "" && r.Method == "GET" {
			content, _ := files.ReadFile(f)
			w.Header().Set("Content-Type", map[string]string{"/": "text/html; charset=utf-8", "/app.js": "text/javascript; charset=utf-8", "/app.css": "text/css; charset=utf-8", "/sample": "text/plain; charset=utf-8"}[r.URL.Path])
			w.Write(content)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		out := json.NewEncoder(w)
		if r.URL.Path == "/schema" && r.Method == "GET" {
			out.Encode(map[string]any{"groups": model.Groups, "fields": model.Fields, "version": version})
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
	addr := flag.String("addr", "127.0.0.1:0", "IPv4 loopback address")
	headless := flag.Bool("no-open", false, "do not open browser")
	flag.Parse()
	a, e := net.ResolveTCPAddr("tcp4", *addr)
	if e != nil || !a.IP.IsLoopback() {
		log.Fatal("Use a loopback address")
	}
	listener, e := net.ListenTCP("tcp4", a)
	if e != nil {
		log.Fatal(e)
	}
	host := listener.Addr().String()
	url := "http://" + host
	fmt.Println("InfraLens", version, url)
	if !*headless {
		cmd := exec.Command("xdg-open", url)
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("open", url)
		case "windows":
			cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
		}
		go cmd.Run()
	}
	srv := http.Server{Handler: handler(host), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	log.Fatal(srv.Serve(listener))
}
