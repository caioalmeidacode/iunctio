package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const appVersion = "1.0.0-alpha.1"

//go:embed web
var webFS embed.FS

type session struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

func dataRoot() string {
	if d := os.Getenv("IUNCTIO_DATA"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		if ad := os.Getenv("APPDATA"); ad != "" {
			return filepath.Join(ad, "Iunctio")
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".iunctio")
	}
	return "iunctio-data"
}

func main() {
	background := flag.Bool("background", false, "inicia sem abrir a janela")
	flag.Parse()

	root := dataRoot()
	os.MkdirAll(root, 0o755)

	if !acquireSingleInstance() {
		if !*background {
			var prev session
			if readJSON(filepath.Join(root, "session.json"), &prev) == nil && prev.Port > 0 {
				openWindow(root, fmt.Sprintf("http://127.0.0.1:%d/?t=%s", prev.Port, prev.Token))
			}
		}
		return
	}

	prepareProcess()

	st, err := openStore(root)
	if err != nil {
		fatal("Não foi possível abrir a pasta de dados:\n" + err.Error())
	}

	tb := make([]byte, 16)
	rand.Read(tb)
	token := hex.EncodeToString(tb)

	node := newNode(st)

	mux := http.NewServeMux()
	registerAPI(mux, node, token)
	sub, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".woff2") {
			w.Header().Set("Cache-Control", "public, max-age=31536000")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})

	ln, err := listenLocal()
	if err != nil {
		fatal("Não foi possível iniciar o servidor local:\n" + err.Error())
	}
	port := ln.Addr().(*net.TCPAddr).Port
	writeJSON(filepath.Join(root, "session.json"), session{Port: port, Token: token})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)

	go integrateSystem(st)
	node.run()

	url := fmt.Sprintf("http://127.0.0.1:%d/?t=%s", port, token)
	if !*background || !st.Get().Onboarded {
		openWindow(root, url)
	}

	runPlatform(node, func() { openWindow(root, url) }, func() {
		node.shutdown()
		os.Remove(filepath.Join(root, "session.json"))
	})
}

func listenLocal() (net.Listener, error) {
	for _, p := range []int{47640, 47641, 47642} {
		if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p)); err == nil {
			return ln, nil
		}
	}
	return net.Listen("tcp", "127.0.0.1:0")
}
