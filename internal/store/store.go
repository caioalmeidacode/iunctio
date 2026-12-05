package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"nemesis/internal/layout"
)

type KnownPeer struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Addr     string           `json:"addr"`
	Monitors []layout.Monitor `json:"monitors"`
	LastSeen int64            `json:"lastSeen"`
}

type Settings struct {
	MachineID           string                `json:"machineId"`
	Name                string                `json:"name"`
	Key                 string                `json:"key"`
	Onboarded           bool                  `json:"onboarded"`
	Layout              layout.Layout         `json:"layout"`
	Peers               map[string]*KnownPeer `json:"peers"`
	Manual              []string              `json:"manual"`
	Clipboard           bool                  `json:"clipboard"`
	Files               bool                  `json:"files"`
	FileLimitMB         int                   `json:"fileLimitMB"`
	HideCursor          bool                  `json:"hideCursor"`
	KeepAwake           bool                  `json:"keepAwake"`
	Hotkeys             bool                  `json:"hotkeys"`
	SwitchWhileDragging bool                  `json:"switchWhileDragging"`
	Autostart           bool                  `json:"autostart"`
	Paused              bool                  `json:"paused"`
	PullAudio           bool                  `json:"pullAudio"`
	RemoteUAC           bool                  `json:"remoteUAC"`
	FirewallFor         string                `json:"firewallFor"`
}

func defaultSettings() Settings {
	id := make([]byte, 16)
	rand.Read(id)
	host, _ := os.Hostname()
	return Settings{
		MachineID:   hex.EncodeToString(id),
		Name:        host,
		Peers:       map[string]*KnownPeer{},
		Clipboard:   true,
		Files:       true,
		FileLimitMB: 512,
		HideCursor:  true,
		KeepAwake:   true,
		Hotkeys:     true,
		Autostart:   true,
		PullAudio:   true,
	}
}

func (s Settings) clone() Settings {
	c := s
	c.Layout = s.Layout.Clone()
	c.Manual = append([]string(nil), s.Manual...)
	c.Peers = make(map[string]*KnownPeer, len(s.Peers))
	for k, v := range s.Peers {
		p := *v
		p.Monitors = append([]layout.Monitor(nil), v.Monitors...)
		c.Peers[k] = &p
	}
	return c
}

type Store struct {
	mu   sync.Mutex
	path string
	s    Settings
}

func Open(root string) (*Store, error) {
	st := &Store{path: filepath.Join(root, "settings.json"), s: defaultSettings()}
	if err := ReadJSON(st.path, &st.s); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if len(st.s.MachineID) != 32 {
		st.s.MachineID = defaultSettings().MachineID
	}
	if st.s.Peers == nil {
		st.s.Peers = map[string]*KnownPeer{}
	}
	if st.s.Layout.Positions == nil {
		st.s.Layout.Positions = map[string]layout.Point{}
	}
	if st.s.FileLimitMB <= 0 {
		st.s.FileLimitMB = 512
	}
	return st, WriteJSON(st.path, st.s)
}

func (st *Store) Get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.s.clone()
}

func (st *Store) Update(fn func(*Settings)) Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	fn(&st.s)
	WriteJSON(st.path, st.s)
	return st.s.clone()
}

func ReadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
