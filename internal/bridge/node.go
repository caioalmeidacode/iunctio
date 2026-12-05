package bridge

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"

	"nemesis/internal/events"
	"nemesis/internal/layout"
	"nemesis/internal/seal"
	"nemesis/internal/store"
)

type Sighting struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Addr     string `json:"addr"`
	WrongKey bool   `json:"wrongKey"`
	Seen     int64  `json:"seen"`
}

type Node struct {
	Store     *store.Store
	selfID    string
	Ctl       *Controller
	clip      *Clipboard
	mu        sync.Mutex
	peers     map[string]*Peer
	sightings map[string]*Sighting
	dialing   map[string]bool
	failures  map[string]string
	monitors  []layout.Monitor
	master    []byte
	warned    map[string]bool
	audio     *audioHub
}

func NewNode(st *store.Store) *Node {
	s := st.Get()
	n := &Node{
		Store: st, selfID: s.MachineID, peers: map[string]*Peer{}, sightings: map[string]*Sighting{},
		dialing: map[string]bool{}, failures: map[string]string{}, warned: map[string]bool{},
	}
	n.master = seal.MasterKey(s.Key)
	n.audio = newAudioHub(n)
	n.Ctl = newController(n)
	n.clip = newClipboard(n)
	n.monitors = enumMonitors()
	n.ensurePosition(n.selfID)
	n.rebuild()
	return n
}

func (n *Node) Master() []byte {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.master
}

func (n *Node) hasKey() bool {
	return len(seal.NormalizeKey(n.Store.Get().Key)) >= seal.MinKeyLength
}

func (n *Node) Run() {
	go n.listen()
	go n.discover()
	go n.dialLoop()
	go n.awakeLoop()
}

func (n *Node) listen() {
	for {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", tcpPort))
		if err != nil {
			time.Sleep(3 * time.Second)
			continue
		}
		for {
			c, err := ln.Accept()
			if err != nil {
				break
			}
			go n.establish(c, false)
		}
		ln.Close()
	}
}

func (n *Node) Dial(addr string) {
	n.mu.Lock()
	if n.dialing[addr] {
		n.mu.Unlock()
		return
	}
	n.dialing[addr] = true
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.dialing, addr)
		n.mu.Unlock()
	}()
	c, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		n.setFailure(addr, "sem resposta")
		return
	}
	n.establish(c, true)
}

func (n *Node) setFailure(addr, why string) {
	n.mu.Lock()
	if why == "" {
		delete(n.failures, addr)
	} else {
		n.failures[addr] = why
	}
	n.mu.Unlock()
	n.Changed()
}

func (n *Node) hello() Hello {
	s := n.Store.Get()
	n.mu.Lock()
	mons := append([]layout.Monitor(nil), n.monitors...)
	n.mu.Unlock()
	return Hello{ID: n.selfID, Name: s.Name, Monitors: mons, Layout: s.Layout}
}

func (n *Node) establish(c net.Conn, dialer bool) {
	if !n.hasKey() {
		c.Close()
		return
	}
	if tc, ok := c.(*net.TCPConn); ok {
		tc.SetNoDelay(true)
		tc.SetKeepAlive(true)
		tc.SetKeepAlivePeriod(5 * time.Second)
	}
	addr := c.RemoteAddr().String()
	h, tx, rx, err := handshake(c, dialer, n.Master(), n.selfID, n.hello())
	if err != nil {
		c.Close()
		if err == errWrongKey {
			n.setFailure(addr, "chave de segurança diferente")
			n.warnWrongKey(HostOf(addr), "")
		} else if dialer && err != errSelf {
			n.setFailure(addr, "falha no handshake")
		}
		return
	}
	n.setFailure(addr, "")
	p := newPeer(n, c, dialer, h, tx, rx)
	if !n.register(p) {
		c.Close()
		return
	}
	go p.writeLoop()
	n.adoptLayout(h.Layout)
	p.readLoop()
	n.unregister(p)
}

func (n *Node) register(p *Peer) bool {
	n.mu.Lock()
	old := n.peers[p.id]
	if old != nil && !old.closed() {
		newDialerIsSmaller := (p.dialer && n.selfID < p.id) || (!p.dialer && p.id < n.selfID)
		if !newDialerIsSmaller {
			n.mu.Unlock()
			return false
		}
		old.close()
	}
	n.peers[p.id] = p
	n.mu.Unlock()
	if old != nil {
		n.Ctl.peerGone(p.id)
		n.clip.peerGone(p.id)
	}
	host := HostOf(p.addr)
	n.Store.Update(func(s *store.Settings) {
		kp := s.Peers[p.id]
		if kp == nil {
			kp = &store.KnownPeer{ID: p.id}
			s.Peers[p.id] = kp
		}
		kp.Name = p.Name()
		kp.Addr = net.JoinHostPort(host, strconv.Itoa(tcpPort))
		kp.Monitors = p.Monitors()
		kp.LastSeen = time.Now().Unix()
	})
	n.ensurePosition(p.id)
	n.rebuild()
	n.Changed()
	return true
}

func (n *Node) unregister(p *Peer) {
	n.mu.Lock()
	current := n.peers[p.id] == p
	if current {
		delete(n.peers, p.id)
	}
	n.mu.Unlock()
	p.close()
	n.audio.stopServing(p.id)
	if !current {
		return
	}
	n.Store.Update(func(s *store.Settings) {
		if kp := s.Peers[p.id]; kp != nil {
			kp.LastSeen = time.Now().Unix()
		}
	})
	n.Ctl.peerGone(p.id)
	n.clip.peerGone(p.id)
	n.rebuild()
	n.Changed()
}

func (n *Node) peer(id string) *Peer {
	n.mu.Lock()
	defer n.mu.Unlock()
	if p := n.peers[id]; p != nil && !p.closed() {
		return p
	}
	return nil
}

func (n *Node) online() []*Peer {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]*Peer, 0, len(n.peers))
	for _, p := range n.peers {
		if !p.closed() {
			out = append(out, p)
		}
	}
	return out
}

func (n *Node) broadcast(typ byte, payload []byte) {
	for _, p := range n.online() {
		p.send(typ, payload)
	}
}

func (n *Node) broadcastJSON(typ byte, v any) {
	b, err := json.Marshal(v)
	if err == nil {
		n.broadcast(typ, b)
	}
}

func (n *Node) dialLoop() {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		n.dialKnown()
		<-t.C
	}
}

func (n *Node) dialKnown() {
	if !n.hasKey() {
		return
	}
	s := n.Store.Get()
	for id, kp := range s.Peers {
		if kp.Addr != "" && n.peer(id) == nil {
			go n.Dial(kp.Addr)
		}
	}
	for _, addr := range s.Manual {
		if !n.connectedTo(addr) {
			go n.Dial(WithPort(addr))
		}
	}
}

func (n *Node) connectedTo(addr string) bool {
	host := HostOf(WithPort(addr))
	for _, p := range n.online() {
		if HostOf(p.addr) == host {
			return true
		}
	}
	return false
}

func (n *Node) ReconnectAll() {
	for _, p := range n.online() {
		p.close()
	}
	time.Sleep(300 * time.Millisecond)
	n.dialKnown()
}

func (n *Node) onBeacon(id, name, ip string, port int, valid bool) {
	n.mu.Lock()
	key := id + "@" + ip
	sg := n.sightings[key]
	if sg == nil {
		sg = &Sighting{ID: id}
		n.sightings[key] = sg
	}
	fresh := sg.Name != name || sg.WrongKey == valid
	sg.Name, sg.Addr, sg.WrongKey, sg.Seen = name, ip, !valid, time.Now().Unix()
	_, connected := n.peers[id]
	n.mu.Unlock()
	if !valid {
		n.warnWrongKey(ip, name)
	} else if !connected && n.hasKey() {
		go n.Dial(net.JoinHostPort(ip, strconv.Itoa(port)))
	}
	if fresh {
		n.Changed()
	}
}

func (n *Node) warnWrongKey(ip, name string) {
	n.mu.Lock()
	seen := n.warned[ip]
	n.warned[ip] = true
	n.mu.Unlock()
	if seen {
		return
	}
	who := ip
	if name != "" {
		who = name + " (" + ip + ")"
	}
	notify("Chave de segurança diferente", who+" usa outra chave. Use a mesma chave nas duas máquinas.")
}

func (n *Node) SetKey(k string) {
	n.Store.Update(func(s *store.Settings) { s.Key = seal.FormatKey(k) })
	n.mu.Lock()
	n.master = seal.MasterKey(k)
	n.warned = map[string]bool{}
	n.failures = map[string]string{}
	n.mu.Unlock()
	go n.ReconnectAll()
	n.Changed()
}

func (n *Node) setMonitors(m []layout.Monitor) {
	n.mu.Lock()
	n.monitors = m
	n.mu.Unlock()
	n.broadcastJSON(msgMonitors, m)
	n.rebuild()
	n.Changed()
}

func (n *Node) ensurePosition(id string) {
	s := n.Store.Get()
	if _, ok := s.Layout.Positions[id]; ok {
		return
	}
	mons := n.allMonitors(s)
	n.Store.Update(func(s *store.Settings) {
		if _, ok := s.Layout.Positions[id]; ok {
			return
		}
		s.Layout.Positions[id] = layout.PlaceBeside(s.Layout, mons, id)
		if id != n.selfID {
			s.Layout.Version = time.Now().UnixMilli()
			s.Layout.Author = n.selfID
		}
	})
	if id != n.selfID {
		n.broadcastJSON(msgLayout, n.Store.Get().Layout)
	}
}

func (n *Node) adoptLayout(l layout.Layout) {
	if l.Positions == nil {
		return
	}
	changed := false
	n.Store.Update(func(s *store.Settings) {
		if l.NewerThan(s.Layout) {
			s.Layout = layout.MergeLayouts(l, s.Layout)
			changed = true
		}
	})
	if changed {
		n.rebuild()
		n.Changed()
	}
}

func (n *Node) SetLayout(pos map[string]layout.Point) layout.Layout {
	l := n.Store.Update(func(s *store.Settings) {
		for id, p := range pos {
			s.Layout.Positions[id] = p
		}
		s.Layout.Version = time.Now().UnixMilli()
		s.Layout.Author = n.selfID
	}).Layout
	n.broadcastJSON(msgLayout, l)
	n.rebuild()
	n.Changed()
	return l
}

func (n *Node) Forget(id string) {
	if p := n.peer(id); p != nil {
		p.send(msgBye, nil)
		time.AfterFunc(200*time.Millisecond, p.close)
	}
	n.Store.Update(func(s *store.Settings) {
		if kp := s.Peers[id]; kp != nil {
			host := HostOf(kp.Addr)
			kept := s.Manual[:0]
			for _, m := range s.Manual {
				if HostOf(WithPort(m)) != host {
					kept = append(kept, m)
				}
			}
			s.Manual = kept
		}
		delete(s.Peers, id)
		delete(s.Layout.Positions, id)
	})
	n.rebuild()
	n.Changed()
}

func (n *Node) allMonitors(s store.Settings) map[string][]layout.Monitor {
	mons := map[string][]layout.Monitor{}
	n.mu.Lock()
	mons[n.selfID] = append([]layout.Monitor(nil), n.monitors...)
	n.mu.Unlock()
	for id, kp := range s.Peers {
		mons[id] = kp.Monitors
	}
	for _, p := range n.online() {
		mons[p.id] = p.Monitors()
	}
	return mons
}

func (n *Node) rebuild() {
	s := n.Store.Get()
	mons := map[string][]layout.Monitor{}
	n.mu.Lock()
	mons[n.selfID] = append([]layout.Monitor(nil), n.monitors...)
	n.mu.Unlock()
	for _, p := range n.online() {
		mons[p.id] = p.Monitors()
	}
	n.Ctl.setWorld(layout.BuildWorld(n.selfID, s.Layout, mons))
}

func (n *Node) handle(p *Peer, typ byte, b []byte) {
	switch typ {
	case msgMonitors:
		var m []layout.Monitor
		if json.Unmarshal(b, &m) == nil {
			p.setMonitors(m)
			n.Store.Update(func(s *store.Settings) {
				if kp := s.Peers[p.id]; kp != nil {
					kp.Monitors = m
				}
			})
			n.rebuild()
			n.Changed()
		}
	case msgLayout:
		var l layout.Layout
		if json.Unmarshal(b, &l) == nil {
			n.adoptLayout(l)
		}
	case msgEnter, msgMove, msgMoveRel, msgButton, msgWheel, msgKey, msgLeave, msgTakeover, msgCapture:
		n.Ctl.remote(p, typ, b)
	case msgLock:
		n.Ctl.returnLocal()
		lockWorkstation()
	case msgAwake:
		if n.Store.Get().KeepAwake {
			keepAwake()
		}
	case msgStreamStart, msgStreamData, msgStreamEnd, msgFilesOffer, msgFilesRequest:
		n.clip.handle(p, typ, b)
	case msgAudioStart:
		if n.Ctl.controlledByPeer(p.id) {
			n.audio.serve(p, true)
		}
	case msgAudioStop:
		n.audio.serve(p, false)
	case msgAudioData:
		n.audio.feed(decodeAudio(b))
	}
}

func decodeAudio(b []byte) []int16 {
	out := make([]int16, len(b)/2)
	for i := range out {
		out[i] = int16(b[i*2]) | int16(b[i*2+1])<<8
	}
	return out
}

func (n *Node) awakeLoop() {
	t := time.NewTicker(45 * time.Second)
	defer t.Stop()
	for range t.C {
		if n.Store.Get().KeepAwake && n.Ctl.activeSince(60*time.Second) {
			n.broadcast(msgAwake, nil)
		}
	}
}

func (n *Node) ReapplyAudio() {
	go n.audio.pull(n.Ctl.currentTarget())
}

func (n *Node) Shutdown() {
	n.audio.closeAll()
	n.Ctl.returnLocal()
	for _, p := range n.online() {
		p.send(msgBye, nil)
	}
	time.Sleep(150 * time.Millisecond)
}

func (n *Node) Changed() {
	updateTray(n.trayText())
	events.Default.EmitSoon("state", func() any { return n.State() })
}

func (n *Node) trayText() string {
	s := n.Store.Get()
	names := []string{}
	for _, p := range n.online() {
		names = append(names, p.Name())
	}
	sort.Strings(names)
	switch {
	case s.Paused:
		return "Nemesis — pausado"
	case len(names) == 0:
		return "Nemesis — procurando máquinas"
	default:
		t := "Nemesis — conectado a "
		for i, nm := range names {
			if i > 0 {
				t += ", "
			}
			t += nm
		}
		return t
	}
}

func HostOf(addr string) string {
	h, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return h
}

func WithPort(addr string) string {
	if _, _, err := net.SplitHostPort(addr); err == nil {
		return addr
	}
	return net.JoinHostPort(addr, strconv.Itoa(tcpPort))
}
