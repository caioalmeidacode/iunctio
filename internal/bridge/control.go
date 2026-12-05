package bridge

import (
	"encoding/binary"
	"runtime"
	"sync"
	"time"

	"nemesis/internal/layout"
	"nemesis/internal/store"
)

const (
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	wmRButtonUp   = 0x0205
	wmMButtonDown = 0x0207
	wmMButtonUp   = 0x0208
	wmMouseWheel  = 0x020A
	wmXButtonDown = 0x020B
	wmXButtonUp   = 0x020C
	wmMouseHWheel = 0x020E
)

const (
	vkLShift   = 0xA0
	vkRShift   = 0xA1
	vkLControl = 0xA2
	vkRControl = 0xA3
	vkLMenu    = 0xA4
	vkRMenu    = 0xA5
	vkLWin     = 0x5B
	vkRWin     = 0x5C
	vkMaskKey  = 0xE8
	vkF1       = 0x70
	vkF4       = 0x73
	vkL        = 0x4C
	vkP        = 0x50
	vkR        = 0x52
)

const captureInterval = 25 * time.Millisecond

type MouseEvent struct {
	Msg      uint32
	Pt       layout.Point
	Data     uint32
	Injected bool
}

type KeyEvent struct {
	VK, Scan uint16
	Ext, Up  bool
	Injected bool
}

type keyInfo struct {
	scan uint16
	ext  bool
}

type controlOptions struct {
	hideCursor          bool
	hotkeys             bool
	switchWhileDragging bool
	paused              bool
}

var injector = make(chan func(), 8192)

func init() {
	go func() {
		runtime.LockOSThread()
		for f := range injector {
			f()
		}
	}()
}

type Controller struct {
	n             *Node
	mu            sync.Mutex
	pending       []func()
	opt           controlOptions
	world         layout.World
	target        string
	tp            *Peer
	pos           layout.Point
	park          layout.Point
	settle        bool
	exitLocal     layout.Point
	remoteKeys    map[uint16]keyInfo
	remoteButtons uint8
	localKeys     map[uint16]keyInfo
	localButtons  uint8
	mods          map[uint16]bool
	swallow       map[uint16]bool
	controlledBy  string
	moveBurst     int
	burstStart    time.Time
	lastPhysical  time.Time
	targetGrabbed bool
	grabbed       bool
	grabGen       int
}

func newController(n *Node) *Controller {
	c := &Controller{
		n: n, remoteKeys: map[uint16]keyInfo{}, localKeys: map[uint16]keyInfo{},
		mods: map[uint16]bool{}, swallow: map[uint16]bool{},
	}
	c.ApplySettings(n.Store.Get())
	return c
}

func (c *Controller) lock() { c.mu.Lock() }

func (c *Controller) unlock() {
	fs := c.pending
	c.pending = nil
	c.mu.Unlock()
	for _, f := range fs {
		select {
		case injector <- f:
		default:
		}
	}
}

func (c *Controller) later(f func()) { c.pending = append(c.pending, f) }

func (c *Controller) ApplySettings(s store.Settings) {
	c.lock()
	c.opt = controlOptions{hideCursor: s.HideCursor, hotkeys: s.Hotkeys, switchWhileDragging: s.SwitchWhileDragging, paused: s.Paused}
	if c.opt.paused {
		c.returnLocalLocked()
	}
	c.unlock()
}

func (c *Controller) setWorld(w layout.World) {
	c.lock()
	c.world = w
	if c.target != "" && !w.Has(c.target) {
		c.returnLocalLocked()
	}
	c.unlock()
}

type ControlState struct {
	Active       string   `json:"active"`
	ControlledBy string   `json:"controlledBy"`
	Order        []string `json:"order"`
}

func (c *Controller) State() ControlState {
	c.lock()
	defer c.unlock()
	active := c.target
	if active == "" {
		active = c.n.selfID
		if c.controlledBy != "" {
			active = c.controlledBy
		}
	}
	return ControlState{Active: active, ControlledBy: c.controlledBy, Order: c.world.Order()}
}

func (c *Controller) currentTarget() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.target
}

func (c *Controller) controlledByPeer(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.controlledBy == id
}

// pullAudio starts or stops pulling the current target's sound after the target
// machine changed. Safe to call with c.mu held; the work runs on its own.
func (c *Controller) pullAudio() {
	target := c.target
	go c.n.audio.pull(target)
}

func (c *Controller) activeSince(d time.Duration) bool {
	c.lock()
	defer c.unlock()
	return time.Since(c.lastPhysical) < d
}

func (c *Controller) changed() { go c.n.Changed() }

func (c *Controller) RawMouse(dx, dy int32) {
	c.lock()
	defer c.unlock()
	if c.target != "" || c.controlledBy != "" || c.opt.paused {
		return
	}
	if c.localButtons != 0 && !c.opt.switchWhileDragging {
		return
	}
	s, q, ok := c.world.EdgeCrossing(getCursorPos(), dx, dy)
	if ok {
		c.enterLocked(s.Machine, q)
	}
}

func buttonOf(msg, data uint32) (byte, bool, bool) {
	switch msg {
	case wmLButtonDown:
		return 0, true, true
	case wmLButtonUp:
		return 0, false, true
	case wmRButtonDown:
		return 1, true, true
	case wmRButtonUp:
		return 1, false, true
	case wmMButtonDown:
		return 2, true, true
	case wmMButtonUp:
		return 2, false, true
	case wmXButtonDown, wmXButtonUp:
		b := byte(3)
		if data>>16 == 2 {
			b = 4
		}
		return b, msg == wmXButtonDown, true
	}
	return 0, false, false
}

func (c *Controller) Mouse(ev MouseEvent) bool {
	if ev.Injected {
		return false
	}
	c.lock()
	defer c.unlock()
	c.physicalLocked(ev.Msg == wmMouseMove)
	btn, down, isButton := buttonOf(ev.Msg, ev.Data)
	if c.target == "" {
		if isButton {
			if down {
				c.localButtons |= 1 << btn
			} else {
				c.localButtons &^= 1 << btn
			}
		}
		return false
	}
	switch {
	case ev.Msg == wmMouseMove:
		dx, dy := ev.Pt.X-c.park.X, ev.Pt.Y-c.park.Y
		if c.settle {
			c.settle = false
			if dx > 200 || dx < -200 || dy > 200 || dy < -200 {
				setCursorPos(c.park)
				return true
			}
		}
		if dx != 0 || dy != 0 {
			c.moveRemoteLocked(dx, dy)
		}
	case isButton:
		if down {
			c.remoteButtons |= 1 << btn
		} else {
			c.remoteButtons &^= 1 << btn
		}
		c.tp.send(msgButton, []byte{btn, boolByte(down)})
	case ev.Msg == wmMouseWheel || ev.Msg == wmMouseHWheel:
		b := make([]byte, 5)
		b[0] = boolByte(ev.Msg == wmMouseHWheel)
		binary.LittleEndian.PutUint32(b[1:], uint32(int32(int16(ev.Data>>16))))
		c.tp.send(msgWheel, b)
	}
	return true
}

func (c *Controller) Key(ev KeyEvent) bool {
	if ev.Injected {
		return false
	}
	c.lock()
	defer c.unlock()
	c.physicalLocked(false)
	if ev.Up {
		delete(c.mods, ev.VK)
	} else {
		c.mods[ev.VK] = true
	}
	switch {
	case c.swallow[ev.VK]:
		if ev.Up {
			delete(c.swallow, ev.VK)
		}
		return true
	case !ev.Up && c.opt.hotkeys && c.ctrlAlt() && c.hotkeyLocked(ev.VK):
		c.swallow[ev.VK] = true
		return true
	case c.target == "":
		if ev.Up {
			delete(c.localKeys, ev.VK)
		} else {
			c.localKeys[ev.VK] = keyInfo{ev.Scan, ev.Ext}
		}
		return false
	}
	if ev.Up {
		delete(c.remoteKeys, ev.VK)
	} else {
		c.remoteKeys[ev.VK] = keyInfo{ev.Scan, ev.Ext}
	}
	c.tp.send(msgKey, encodeKey(ev.VK, ev.Scan, ev.Ext, ev.Up))
	return true
}

func (c *Controller) ctrlAlt() bool {
	return (c.mods[vkLControl] || c.mods[vkRControl]) && (c.mods[vkLMenu] || c.mods[vkRMenu])
}

func (c *Controller) hotkeyLocked(vk uint16) bool {
	switch {
	case vk == vkP:
		go c.n.setPaused(!c.opt.paused)
		return true
	case c.opt.paused:
		return false
	case vk >= vkF1 && vk <= vkF4:
		ids := c.world.Order()
		i := int(vk - vkF1)
		if i >= len(ids) {
			return true
		}
		if ids[i] == c.n.selfID {
			c.returnLocalLocked()
		} else if pt, ok := c.world.PrimaryCenter(ids[i]); ok && ids[i] != c.target {
			c.enterLocked(ids[i], pt)
		}
		return true
	case vk == vkL:
		c.returnLocalLocked()
		c.n.broadcast(msgLock, nil)
		c.later(lockWorkstation)
		return true
	case vk == vkR:
		go c.n.ReconnectAll()
		return true
	}
	return false
}

func (c *Controller) physicalLocked(move bool) {
	now := time.Now()
	c.lastPhysical = now
	if c.controlledBy == "" {
		return
	}
	if move {
		if now.Sub(c.burstStart) > 300*time.Millisecond {
			c.burstStart, c.moveBurst = now, 0
		}
		c.moveBurst++
		if c.moveBurst < 3 {
			return
		}
	}
	if p := c.n.peer(c.controlledBy); p != nil {
		p.send(msgTakeover, nil)
	}
	c.controlledBy = ""
	c.changed()
}

func (c *Controller) parkPoint() layout.Point {
	if pt, ok := c.world.PrimaryCenter(c.n.selfID); ok {
		return c.world.ToLocal(c.n.selfID, pt)
	}
	return getCursorPos()
}

func (c *Controller) enterLocked(machine string, at layout.Point) {
	p := c.n.peer(machine)
	if p == nil {
		return
	}
	if c.target == "" {
		c.exitLocal = getCursorPos()
		c.releaseLocalKeysLocked()
		c.localButtons = 0
		c.park = c.parkPoint()
		setCursorPos(c.park)
		c.settle = true
		if c.opt.hideCursor {
			hideCursor()
		}
	} else if c.target != machine {
		c.releaseRemoteLocked()
		c.tp.send(msgLeave, nil)
	}
	c.target, c.tp, c.pos = machine, p, at
	c.targetGrabbed = false
	p.send(msgEnter, encodePoint(c.world.ToLocal(machine, at)))
	c.pullAudio()
	c.changed()
}

func (c *Controller) moveRemoteLocked(dx, dy int32) {
	if c.targetGrabbed {
		c.tp.send(msgMoveRel, encodePoint(layout.Point{X: dx, Y: dy}))
		return
	}
	cross := c.remoteButtons == 0 || c.opt.switchWhileDragging
	m, to := c.world.Step(c.target, c.pos, dx, dy, cross)
	switch {
	case m == c.n.selfID:
		c.leaveLocked(c.world.ToLocal(m, to))
	case m != c.target:
		c.enterLocked(m, to)
	case to != c.pos:
		c.pos = to
		c.tp.send(msgMove, encodePoint(c.world.ToLocal(m, to)))
	}
}

func (c *Controller) leaveLocked(local layout.Point) {
	if c.target == "" {
		return
	}
	c.releaseRemoteLocked()
	c.tp.send(msgLeave, nil)
	c.target, c.tp, c.targetGrabbed = "", nil, false
	setCursorPos(local)
	showCursor()
	c.pullAudio()
	c.changed()
	go c.n.clip.becameActive()
}

func (c *Controller) returnLocalLocked() {
	c.leaveLocked(c.exitLocal)
}

func (c *Controller) returnLocal() {
	c.lock()
	c.returnLocalLocked()
	c.unlock()
}

func (c *Controller) releaseLocalKeysLocked() {
	keys := c.localKeys
	c.localKeys = map[uint16]keyInfo{}
	if len(keys) == 0 {
		return
	}
	masked := hasMenuOrWin(keys)
	c.later(func() {
		if masked {
			injectKey(vkMaskKey, 0, false, false)
			injectKey(vkMaskKey, 0, false, true)
		}
		for vk, k := range keys {
			injectKey(vk, k.scan, k.ext, true)
		}
	})
}

func hasMenuOrWin(m map[uint16]keyInfo) bool {
	for _, vk := range []uint16{vkLMenu, vkRMenu, vkLWin, vkRWin} {
		if _, ok := m[vk]; ok {
			return true
		}
	}
	return false
}

func (c *Controller) releaseRemoteLocked() {
	if c.tp == nil {
		return
	}
	if hasMenuOrWin(c.remoteKeys) {
		c.tp.send(msgKey, encodeKey(vkMaskKey, 0, false, false))
		c.tp.send(msgKey, encodeKey(vkMaskKey, 0, false, true))
	}
	for vk, k := range c.remoteKeys {
		c.tp.send(msgKey, encodeKey(vk, k.scan, k.ext, true))
	}
	for b := byte(0); b < 5; b++ {
		if c.remoteButtons&(1<<b) != 0 {
			c.tp.send(msgButton, []byte{b, 0})
		}
	}
	c.remoteKeys = map[uint16]keyInfo{}
	c.remoteButtons = 0
}

func (c *Controller) peerGone(id string) {
	c.lock()
	defer c.unlock()
	if c.target == id {
		c.remoteKeys = map[uint16]keyInfo{}
		c.remoteButtons = 0
		c.target, c.tp, c.targetGrabbed = "", nil, false
		setCursorPos(c.exitLocal)
		showCursor()
		c.pullAudio()
		c.changed()
	}
	if c.controlledBy == id {
		c.controlledBy = ""
		c.changed()
	}
}

func (c *Controller) remote(p *Peer, typ byte, b []byte) {
	c.lock()
	defer c.unlock()
	if typ == msgTakeover {
		if c.target == p.id {
			c.returnLocalLocked()
		}
		return
	}
	if typ == msgCapture {
		c.grabChangedLocked(p, b)
		return
	}
	if typ == msgEnter {
		pt, ok := decodePoint(b)
		if !ok {
			return
		}
		c.returnLocalLocked()
		c.controlledBy = p.id
		c.moveBurst = 0
		c.grabbed = false
		c.grabGen++
		go c.watchGrab(p, c.grabGen)
		c.later(func() { injectMove(pt) })
		c.changed()
		go c.n.clip.becameActive()
		return
	}
	if c.controlledBy != p.id {
		return
	}
	switch typ {
	case msgLeave:
		c.controlledBy = ""
		c.changed()
	case msgMove:
		if pt, ok := decodePoint(b); ok {
			c.later(func() { injectMove(pt) })
		}
	case msgMoveRel:
		if d, ok := decodePoint(b); ok {
			c.later(func() { injectRelative(d.X, d.Y) })
		}
	case msgButton:
		if len(b) == 2 && b[0] < 5 {
			btn, down := b[0], b[1] == 1
			c.later(func() { injectButton(btn, down) })
		}
	case msgWheel:
		if len(b) == 5 {
			h, d := b[0] == 1, int32(binary.LittleEndian.Uint32(b[1:]))
			c.later(func() { injectWheel(h, d) })
		}
	case msgKey:
		if vk, scan, ext, up, ok := decodeKey(b); ok {
			c.later(func() { injectKey(vk, scan, ext, up) })
		}
	}
}

func (c *Controller) grabChangedLocked(p *Peer, b []byte) {
	if c.target != p.id || len(b) != 9 {
		return
	}
	c.targetGrabbed = b[0] == 1
	if c.targetGrabbed {
		return
	}
	if pt, ok := decodePoint(b[1:]); ok {
		_, c.pos = c.world.Step(c.target, c.world.ToWorld(c.target, pt), 0, 0, false)
	}
}

func (c *Controller) watchGrab(p *Peer, gen int) {
	t := time.NewTicker(captureInterval)
	defer t.Stop()
	for range t.C {
		on := cursorCaptured()
		c.lock()
		if c.grabGen != gen || c.controlledBy != p.id {
			c.unlock()
			return
		}
		changed := on != c.grabbed
		c.grabbed = on
		c.unlock()
		if changed {
			p.send(msgCapture, append([]byte{boolByte(on)}, encodePoint(getCursorPos())...))
		}
	}
}

func encodeKey(vk, scan uint16, ext, up bool) []byte {
	b := make([]byte, 5)
	binary.LittleEndian.PutUint16(b, vk)
	binary.LittleEndian.PutUint16(b[2:], scan)
	if ext {
		b[4] |= 1
	}
	if up {
		b[4] |= 2
	}
	return b
}

func decodeKey(b []byte) (vk, scan uint16, ext, up, ok bool) {
	if len(b) != 5 {
		return
	}
	return binary.LittleEndian.Uint16(b), binary.LittleEndian.Uint16(b[2:]), b[4]&1 != 0, b[4]&2 != 0, true
}

func boolByte(v bool) byte {
	if v {
		return 1
	}
	return 0
}
