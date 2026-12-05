package api

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"nemesis/internal/bridge"
	"nemesis/internal/events"
	"nemesis/internal/layout"
	"nemesis/internal/seal"
	"nemesis/internal/server"
	"nemesis/internal/store"
)

type optionsPatch struct {
	Clipboard           *bool `json:"clipboard"`
	Files               *bool `json:"files"`
	FileLimitMB         *int  `json:"fileLimitMB"`
	HideCursor          *bool `json:"hideCursor"`
	KeepAwake           *bool `json:"keepAwake"`
	Hotkeys             *bool `json:"hotkeys"`
	SwitchWhileDragging *bool `json:"switchWhileDragging"`
	Autostart           *bool `json:"autostart"`
	Paused              *bool `json:"paused"`
	PullAudio           *bool `json:"pullAudio"`
	RemoteUAC           *bool `json:"remoteUAC"`
}

func setIf[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

func cleanName(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 32 {
		s = string(r[:32])
	}
	return s
}

func Register(mux *http.ServeMux, n *bridge.Node, token string) {
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Nemesis") != token && r.URL.Query().Get("t") != token {
				server.WriteError(w, 403, "não autorizado")
				return
			}
			h(w, r)
		}
	}
	state := func(w http.ResponseWriter) { server.WriteJSON(w, n.State()) }

	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) { server.WriteJSON(w, map[string]string{"app": "nemesis"}) })

	mux.HandleFunc("GET /api/state", auth(func(w http.ResponseWriter, r *http.Request) { state(w) }))

	mux.HandleFunc("GET /api/events", auth(func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			server.WriteError(w, 500, "stream indisponível")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		ch := events.Default.Subscribe()
		defer events.Default.Unsubscribe(ch)
		fmt.Fprint(w, ": ok\n\n")
		fl.Flush()
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case b := <-ch:
				fmt.Fprintf(w, "data: %s\n\n", b)
				fl.Flush()
			case <-tick.C:
				b, _ := json.Marshal(events.Event{Type: "state", Data: n.State()})
				fmt.Fprintf(w, "data: %s\n\n", b)
				fl.Flush()
			case <-r.Context().Done():
				return
			}
		}
	}))

	mux.HandleFunc("POST /api/onboard", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Name, Key string }
		if !server.ReadBody(w, r, &req) {
			return
		}
		name := cleanName(req.Name)
		if name == "" {
			server.WriteError(w, 400, "Dê um nome para esta máquina.")
			return
		}
		if len(seal.NormalizeKey(req.Key)) < seal.MinKeyLength {
			server.WriteError(w, 400, fmt.Sprintf("A chave precisa de pelo menos %d letras ou números.", seal.MinKeyLength))
			return
		}
		n.Store.Update(func(s *store.Settings) { s.Name, s.Onboarded = name, true })
		n.SetKey(req.Key)
		state(w)
	}))

	mux.HandleFunc("POST /api/name", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Name string }
		if !server.ReadBody(w, r, &req) {
			return
		}
		name := cleanName(req.Name)
		if name == "" {
			server.WriteError(w, 400, "O nome não pode ficar vazio.")
			return
		}
		n.Store.Update(func(s *store.Settings) { s.Name = name })
		go n.ReconnectAll()
		state(w)
	}))

	mux.HandleFunc("POST /api/key", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Key string }
		if !server.ReadBody(w, r, &req) {
			return
		}
		if len(seal.NormalizeKey(req.Key)) < seal.MinKeyLength {
			server.WriteError(w, 400, fmt.Sprintf("A chave precisa de pelo menos %d letras ou números.", seal.MinKeyLength))
			return
		}
		n.SetKey(req.Key)
		state(w)
	}))

	mux.HandleFunc("GET /api/key/new", auth(func(w http.ResponseWriter, r *http.Request) {
		server.WriteJSON(w, map[string]string{"key": seal.GenerateKey()})
	}))

	mux.HandleFunc("POST /api/options", auth(func(w http.ResponseWriter, r *http.Request) {
		var p optionsPatch
		if !server.ReadBody(w, r, &p) {
			return
		}
		if p.Autostart != nil {
			if err := bridge.SetAutostart(*p.Autostart); err != nil {
				server.WriteError(w, 500, "Não foi possível alterar a inicialização com o Windows: "+err.Error())
				return
			}
		}
		if p.RemoteUAC != nil {
			if err := bridge.SetRemoteUAC(*p.RemoteUAC); err != nil {
				server.WriteError(w, 500, "Não foi possível alterar o comportamento do controle de conta de usuário: "+err.Error())
				return
			}
		}
		pausedBefore := n.Store.Get().Paused
		s := n.Store.Update(func(s *store.Settings) {
			setIf(&s.Clipboard, p.Clipboard)
			setIf(&s.Files, p.Files)
			setIf(&s.HideCursor, p.HideCursor)
			setIf(&s.KeepAwake, p.KeepAwake)
			setIf(&s.Hotkeys, p.Hotkeys)
			setIf(&s.SwitchWhileDragging, p.SwitchWhileDragging)
			setIf(&s.Autostart, p.Autostart)
			setIf(&s.Paused, p.Paused)
			setIf(&s.PullAudio, p.PullAudio)
			setIf(&s.RemoteUAC, p.RemoteUAC)
			if p.FileLimitMB != nil {
				s.FileLimitMB = min(max(*p.FileLimitMB, 1), 1<<16)
			}
		})
		n.Ctl.ApplySettings(s)
		if p.PullAudio != nil {
			n.ReapplyAudio()
		}
		if s.Paused != pausedBefore {
			n.Changed()
		}
		state(w)
	}))

	mux.HandleFunc("POST /api/layout", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Positions map[string]layout.Point `json:"positions"`
		}
		if !server.ReadBody(w, r, &req) {
			return
		}
		n.SetLayout(req.Positions)
		state(w)
	}))

	mux.HandleFunc("POST /api/manual", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Addr string }
		if !server.ReadBody(w, r, &req) {
			return
		}
		addr := strings.TrimSpace(req.Addr)
		host := bridge.HostOf(bridge.WithPort(addr))
		if net.ParseIP(host) == nil {
			if _, err := net.LookupHost(host); err != nil {
				server.WriteError(w, 400, "Endereço inválido. Use o IP da outra máquina, por exemplo 192.168.0.12.")
				return
			}
		}
		n.Store.Update(func(s *store.Settings) {
			for _, m := range s.Manual {
				if m == addr {
					return
				}
			}
			s.Manual = append(s.Manual, addr)
		})
		go n.Dial(bridge.WithPort(addr))
		state(w)
	}))

	mux.HandleFunc("DELETE /api/manual", auth(func(w http.ResponseWriter, r *http.Request) {
		addr := r.URL.Query().Get("addr")
		n.Store.Update(func(s *store.Settings) {
			kept := s.Manual[:0]
			for _, m := range s.Manual {
				if m != addr {
					kept = append(kept, m)
				}
			}
			s.Manual = kept
		})
		n.Changed()
		state(w)
	}))

	mux.HandleFunc("DELETE /api/peers/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		n.Forget(r.PathValue("id"))
		state(w)
	}))

	mux.HandleFunc("POST /api/reconnect", auth(func(w http.ResponseWriter, r *http.Request) {
		go n.ReconnectAll()
		state(w)
	}))
}
