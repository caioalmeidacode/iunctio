package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nemesis/internal/api"
	"nemesis/internal/bridge"
	"nemesis/internal/server"
	"nemesis/internal/store"
	"nemesis/web"
)

func main() {
	if bridge.RunHelperMode(os.Args[1:]) {
		return
	}
	background := flag.Bool("background", false, "inicia sem abrir a janela")
	flag.Parse()

	root := bridge.DataRoot()
	bridge.AdoptLegacyData(root)
	os.MkdirAll(root, 0o755)

	if !bridge.AcquireSingleInstance() {
		if !*background {
			var prev bridge.Session
			if store.ReadJSON(filepath.Join(root, "session.json"), &prev) == nil && prev.Port > 0 {
				bridge.OpenWindow(root, fmt.Sprintf("http://127.0.0.1:%d/?t=%s", prev.Port, prev.Token))
			}
		}
		return
	}

	bridge.PrepareProcess()

	st, err := store.Open(root)
	if err != nil {
		bridge.Fatal("Não foi possível abrir a pasta de dados:\n" + err.Error())
	}

	tb := make([]byte, 16)
	rand.Read(tb)
	token := hex.EncodeToString(tb)

	node := bridge.NewNode(st)

	mux := http.NewServeMux()
	api.Register(mux, node, token)
	files := http.FileServer(http.FS(web.Files))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".woff2") {
			w.Header().Set("Cache-Control", "public, max-age=31536000")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})

	ln, err := server.Listen()
	if err != nil {
		bridge.Fatal("Não foi possível iniciar o servidor local:\n" + err.Error())
	}
	port := ln.Addr().(*net.TCPAddr).Port
	store.WriteJSON(filepath.Join(root, "session.json"), bridge.Session{Port: port, Token: token})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)

	go bridge.IntegrateSystem(st)
	node.Run()

	url := fmt.Sprintf("http://127.0.0.1:%d/?t=%s", port, token)
	if !*background || !st.Get().Onboarded {
		bridge.OpenWindow(root, url)
	}

	bridge.RunPlatform(node, func() { bridge.OpenWindow(root, url) }, func() {
		node.Shutdown()
		os.Remove(filepath.Join(root, "session.json"))
	})
}
