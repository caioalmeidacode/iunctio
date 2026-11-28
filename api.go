package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

type PeerView struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Addr     string    `json:"addr"`
	Online   bool      `json:"online"`
	RTT      float64   `json:"rtt"`
	Version  string    `json:"version"`
	Monitors []Monitor `json:"monitors"`
	LastSeen int64     `json:"lastSeen"`
	Since    int64     `json:"since"`
}

type SelfView struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Monitors []Monitor `json:"monitors"`
	IPs      []string  `json:"ips"`
}

type OptionsView struct {
	Clipboard           bool `json:"clipboard"`
	Files               bool `json:"files"`
	FileLimitMB         int  `json:"fileLimitMB"`
	HideCursor          bool `json:"hideCursor"`
	KeepAwake           bool `json:"keepAwake"`
	Hotkeys             bool `json:"hotkeys"`
	SwitchWhileDragging bool `json:"switchWhileDragging"`
	Autostart           bool `json:"autostart"`
	Paused              bool `json:"paused"`
}

type StateView struct {
	Version     string            `json:"version"`
	Onboarded   bool              `json:"onboarded"`
	Self        SelfView          `json:"self"`
	Key         string            `json:"key"`
	Fingerprint string            `json:"fingerprint"`
	Options     OptionsView       `json:"options"`
	Manual      []string          `json:"manual"`
	Peers       []PeerView        `json:"peers"`
	Sightings   []Sighting        `json:"sightings"`
	Failures    map[string]string `json:"failures"`
	Layout      Layout            `json:"layout"`
	Control     ControlState      `json:"control"`
	Admin       bool              `json:"admin"`
	Exe         string            `json:"exe"`
	Autostart   bool              `json:"autostartActive"`
}

func (n *Node) State() StateView {
	s := n.store.Get()
	n.mu.Lock()
	mons := append([]Monitor(nil), n.monitors...)
	failures := make(map[string]string, len(n.failures))
	for k, v := range n.failures {
		failures[hostOf(k)] = v
	}
	sightings := []Sighting{}
	for _, sg := range n.sightings {
		if _, ok := n.peers[sg.ID]; !ok && time.Since(time.Unix(sg.Seen, 0)) < 10*time.Second {
			sightings = append(sightings, *sg)
		}
	}
	n.mu.Unlock()
	online := map[string]*Peer{}
	for _, p := range n.online() {
		online[p.id] = p
	}
	peers := []PeerView{}
	for id, kp := range s.Peers {
		v := PeerView{ID: id, Name: kp.Name, Addr: hostOf(kp.Addr), Monitors: kp.Monitors, LastSeen: kp.LastSeen}
		if p := online[id]; p != nil {
			v.Online, v.Name, v.Monitors, v.Version = true, p.Name(), p.Monitors(), p.version
			v.Addr = hostOf(p.addr)
			v.RTT = float64(p.RTT().Microseconds()) / 1000
			v.Since = p.since.Unix()
		}
		peers = append(peers, v)
	}
	sort.Slice(peers, func(i, j int) bool { return strings.ToLower(peers[i].Name) < strings.ToLower(peers[j].Name) })
	sort.Slice(sightings, func(i, j int) bool { return sightings[i].Addr < sightings[j].Addr })
	exe, _ := os.Executable()
	return StateView{
		Version: appVersion, Onboarded: s.Onboarded,
		Self:        SelfView{ID: n.selfID, Name: s.Name, Monitors: mons, IPs: append([]string{}, localIPv4()...)},
		Key:         s.Key,
		Fingerprint: keyFingerprint(n.Master()),
		Options: OptionsView{
			Clipboard: s.Clipboard, Files: s.Files, FileLimitMB: s.FileLimitMB, HideCursor: s.HideCursor,
			KeepAwake: s.KeepAwake, Hotkeys: s.Hotkeys, SwitchWhileDragging: s.SwitchWhileDragging,
			Autostart: s.Autostart, Paused: s.Paused,
		},
		Manual: append([]string{}, s.Manual...), Peers: peers, Sightings: sightings, Failures: failures,
		Layout: s.Layout, Control: n.ctl.State(),
		Admin: isAdmin(), Exe: exe, Autostart: autostartActive(),
	}
}

func (n *Node) setPaused(v bool) {
	s := n.store.Update(func(s *Settings) { s.Paused = v })
	n.ctl.applySettings(s)
	if v {
		notify("Iunctio pausado", "A troca entre máquinas está desligada. Ctrl+Alt+P retoma.")
	} else {
		notify("Iunctio ativo", "A troca entre máquinas voltou a funcionar.")
	}
	n.changed()
}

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

func registerAPI(mux *http.ServeMux, n *Node, token string) {
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Iunctio") != token && r.URL.Query().Get("t") != token {
				httpErr(w, 403, "não autorizado")
				return
			}
			h(w, r)
		}
	}
	state := func(w http.ResponseWriter) { writeOK(w, n.State()) }

	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) { writeOK(w, map[string]string{"app": "iunctio"}) })

	mux.HandleFunc("GET /api/state", auth(func(w http.ResponseWriter, r *http.Request) { state(w) }))

	mux.HandleFunc("GET /api/events", auth(func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			httpErr(w, 500, "stream indisponível")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		ch := hub.Subscribe()
		defer hub.Unsubscribe(ch)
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
				b, _ := json.Marshal(Event{Type: "state", Data: n.State()})
				fmt.Fprintf(w, "data: %s\n\n", b)
				fl.Flush()
			case <-r.Context().Done():
				return
			}
		}
	}))

	mux.HandleFunc("POST /api/onboard", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Name, Key string }
		if !readBody(w, r, &req) {
			return
		}
		name := cleanName(req.Name)
		if name == "" {
			httpErr(w, 400, "Dê um nome para esta máquina.")
			return
		}
		if len(normalizeKey(req.Key)) < minKeyLength {
			httpErr(w, 400, fmt.Sprintf("A chave precisa de pelo menos %d letras ou números.", minKeyLength))
			return
		}
		n.store.Update(func(s *Settings) { s.Name, s.Onboarded = name, true })
		n.setKey(req.Key)
		state(w)
	}))

	mux.HandleFunc("POST /api/name", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Name string }
		if !readBody(w, r, &req) {
			return
		}
		name := cleanName(req.Name)
		if name == "" {
			httpErr(w, 400, "O nome não pode ficar vazio.")
			return
		}
		n.store.Update(func(s *Settings) { s.Name = name })
		go n.reconnectAll()
		state(w)
	}))

	mux.HandleFunc("POST /api/key", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Key string }
		if !readBody(w, r, &req) {
			return
		}
		if len(normalizeKey(req.Key)) < minKeyLength {
			httpErr(w, 400, fmt.Sprintf("A chave precisa de pelo menos %d letras ou números.", minKeyLength))
			return
		}
		n.setKey(req.Key)
		state(w)
	}))

	mux.HandleFunc("GET /api/key/new", auth(func(w http.ResponseWriter, r *http.Request) {
		writeOK(w, map[string]string{"key": generateKey()})
	}))

	mux.HandleFunc("POST /api/options", auth(func(w http.ResponseWriter, r *http.Request) {
		var p optionsPatch
		if !readBody(w, r, &p) {
			return
		}
		if p.Autostart != nil {
			if err := setAutostart(*p.Autostart); err != nil {
				httpErr(w, 500, "Não foi possível alterar a inicialização com o Windows: "+err.Error())
				return
			}
		}
		pausedBefore := n.store.Get().Paused
		s := n.store.Update(func(s *Settings) {
			setIf(&s.Clipboard, p.Clipboard)
			setIf(&s.Files, p.Files)
			setIf(&s.HideCursor, p.HideCursor)
			setIf(&s.KeepAwake, p.KeepAwake)
			setIf(&s.Hotkeys, p.Hotkeys)
			setIf(&s.SwitchWhileDragging, p.SwitchWhileDragging)
			setIf(&s.Autostart, p.Autostart)
			setIf(&s.Paused, p.Paused)
			if p.FileLimitMB != nil {
				s.FileLimitMB = min(max(*p.FileLimitMB, 1), 1<<16)
			}
		})
		n.ctl.applySettings(s)
		if s.Paused != pausedBefore {
			n.changed()
		}
		state(w)
	}))

	mux.HandleFunc("POST /api/layout", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Positions map[string]Point `json:"positions"`
		}
		if !readBody(w, r, &req) {
			return
		}
		n.setLayout(req.Positions)
		state(w)
	}))

	mux.HandleFunc("POST /api/manual", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Addr string }
		if !readBody(w, r, &req) {
			return
		}
		addr := strings.TrimSpace(req.Addr)
		host := hostOf(withPort(addr))
		if net.ParseIP(host) == nil {
			if _, err := net.LookupHost(host); err != nil {
				httpErr(w, 400, "Endereço inválido. Use o IP da outra máquina, por exemplo 192.168.0.12.")
				return
			}
		}
		n.store.Update(func(s *Settings) {
			for _, m := range s.Manual {
				if m == addr {
					return
				}
			}
			s.Manual = append(s.Manual, addr)
		})
		go n.dial(withPort(addr))
		state(w)
	}))

	mux.HandleFunc("DELETE /api/manual", auth(func(w http.ResponseWriter, r *http.Request) {
		addr := r.URL.Query().Get("addr")
		n.store.Update(func(s *Settings) {
			kept := s.Manual[:0]
			for _, m := range s.Manual {
				if m != addr {
					kept = append(kept, m)
				}
			}
			s.Manual = kept
		})
		n.changed()
		state(w)
	}))

	mux.HandleFunc("DELETE /api/peers/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		n.forget(r.PathValue("id"))
		state(w)
	}))

	mux.HandleFunc("POST /api/reconnect", auth(func(w http.ResponseWriter, r *http.Request) {
		go n.reconnectAll()
		state(w)
	}))
}

func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		httpErr(w, 400, "requisição inválida")
		return false
	}
	return true
}

func writeOK(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
