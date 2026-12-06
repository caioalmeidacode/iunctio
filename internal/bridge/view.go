package bridge

import (
	"os"
	"sort"
	"strings"
	"time"

	"nemesis/internal/layout"
	"nemesis/internal/seal"
	"nemesis/internal/store"
)

type PeerView struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Addr     string           `json:"addr"`
	Online   bool             `json:"online"`
	RTT      float64          `json:"rtt"`
	Monitors []layout.Monitor `json:"monitors"`
	LastSeen int64            `json:"lastSeen"`
	Since    int64            `json:"since"`
}

type SelfView struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Monitors []layout.Monitor `json:"monitors"`
	IPs      []string         `json:"ips"`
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
	PullAudio           bool `json:"pullAudio"`
	RemoteUAC           bool `json:"remoteUAC"`
}

type StateView struct {
	Onboarded   bool              `json:"onboarded"`
	Self        SelfView          `json:"self"`
	Key         string            `json:"key"`
	Fingerprint string            `json:"fingerprint"`
	Options     OptionsView       `json:"options"`
	Manual      []string          `json:"manual"`
	Peers       []PeerView        `json:"peers"`
	Sightings   []Sighting        `json:"sightings"`
	Failures    map[string]string `json:"failures"`
	Layout      layout.Layout     `json:"layout"`
	Control     ControlState      `json:"control"`
	Admin       bool              `json:"admin"`
	Exe         string            `json:"exe"`
	Autostart   bool              `json:"autostartActive"`
	SecureInput bool              `json:"secureInput"`
}

func (n *Node) State() StateView {
	s := n.Store.Get()
	n.mu.Lock()
	mons := append([]layout.Monitor(nil), n.monitors...)
	failures := make(map[string]string, len(n.failures))
	for k, v := range n.failures {
		failures[HostOf(k)] = v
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
		v := PeerView{ID: id, Name: kp.Name, Addr: HostOf(kp.Addr), Monitors: kp.Monitors, LastSeen: kp.LastSeen}
		if p := online[id]; p != nil {
			v.Online, v.Name, v.Monitors = true, p.Name(), p.Monitors()
			v.Addr = HostOf(p.addr)
			v.RTT = float64(p.RTT().Microseconds()) / 1000
			v.Since = p.since.Unix()
		}
		peers = append(peers, v)
	}
	sort.Slice(peers, func(i, j int) bool { return strings.ToLower(peers[i].Name) < strings.ToLower(peers[j].Name) })
	sort.Slice(sightings, func(i, j int) bool { return sightings[i].Addr < sightings[j].Addr })
	exe, _ := os.Executable()
	return StateView{
		Onboarded:   s.Onboarded,
		Self:        SelfView{ID: n.selfID, Name: s.Name, Monitors: mons, IPs: append([]string{}, localIPv4()...)},
		Key:         s.Key,
		Fingerprint: seal.KeyFingerprint(n.Master()),
		Options: OptionsView{
			Clipboard: s.Clipboard, Files: s.Files, FileLimitMB: s.FileLimitMB, HideCursor: s.HideCursor,
			KeepAwake: s.KeepAwake, Hotkeys: s.Hotkeys, SwitchWhileDragging: s.SwitchWhileDragging,
			Autostart: s.Autostart, Paused: s.Paused,
			PullAudio: s.PullAudio, RemoteUAC: s.RemoteUAC,
		},
		Manual: append([]string{}, s.Manual...), Peers: peers, Sightings: sightings, Failures: failures,
		Layout: s.Layout, Control: n.Ctl.State(),
		Admin: isAdmin(), Exe: exe, Autostart: autostartActive(), SecureInput: secureInputActive(),
	}
}

func (n *Node) setPaused(v bool) {
	s := n.Store.Update(func(s *store.Settings) { s.Paused = v })
	n.Ctl.ApplySettings(s)
	if v {
		notify("Nemesis pausado", "A troca entre máquinas está desligada. Ctrl+Alt+P retoma.")
	} else {
		notify("Nemesis ativo", "A troca entre máquinas voltou a funcionar.")
	}
	n.Changed()
}
