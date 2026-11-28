package main

import (
	"net"
	"testing"
)

func testNode(t *testing.T) (*Node, *Peer) {
	st, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st.Update(func(s *Settings) { s.Key = "TESTTESTTESTTEST" })
	n := newNode(st)
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	lap := &Peer{
		node: n, id: "ffffffffffffffffffffffffffffffff", conn: a, hi: make(chan []byte, 256), lo: make(chan []byte, 8),
		done: make(chan struct{}), name: "Notebook", monitors: []Monitor{{Rect: Rect{0, 0, 1280, 720}, Primary: true}},
	}
	n.peers[lap.id] = lap
	n.store.Update(func(s *Settings) { s.Layout.Positions[lap.id] = Point{1920, 180} })
	n.rebuild()
	return n, lap
}

func next(t *testing.T, p *Peer) (byte, []byte) {
	select {
	case f := <-p.hi:
		return f[0], f[1:]
	default:
		t.Fatal("no frame sent")
		return 0, nil
	}
}

func expectPoint(t *testing.T, p *Peer, typ byte, want Point) {
	t.Helper()
	got, b := next(t, p)
	pt, _ := decodePoint(b)
	if got != typ || pt != want {
		t.Fatalf("expected %d %v, got %d %v", typ, want, got, pt)
	}
}

func TestControllerCrossesWallsAndReturns(t *testing.T) {
	n, lap := testNode(t)
	c := n.ctl

	setCursorPos(Point{1919, 100})
	c.RawMouse(4, 0)
	if len(lap.hi) != 0 {
		t.Fatal("crossed above the notebook where the desktop has a wall")
	}

	setCursorPos(Point{1919, 500})
	c.RawMouse(4, 0)
	expectPoint(t, lap, msgEnter, Point{0, 320})
	park := getCursorPos()
	if park != (Point{960, 540}) {
		t.Fatalf("cursor not parked: %v", park)
	}

	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: Point{park.X + 30, park.Y}})
	expectPoint(t, lap, msgMove, Point{30, 320})

	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: Point{park.X + 150, park.Y}})
	for i := 0; i < 12; i++ {
		c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: Point{park.X + 150, park.Y}})
	}
	for len(lap.hi) > 1 {
		next(t, lap)
	}
	expectPoint(t, lap, msgMove, Point{1279, 320})

	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: Point{park.X, park.Y - 900}})
	expectPoint(t, lap, msgMove, Point{1279, 0})

	if !c.Mouse(MouseEvent{Msg: wmLButtonDown, Pt: park}) {
		t.Fatal("click not captured while on the notebook")
	}
	if typ, b := next(t, lap); typ != msgButton || b[0] != 0 || b[1] != 1 {
		t.Fatal("button down not forwarded")
	}
	c.Mouse(MouseEvent{Msg: wmLButtonUp, Pt: park})
	next(t, lap)

	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: Point{park.X - 1279, park.Y + 400}})
	expectPoint(t, lap, msgMove, Point{0, 400})
	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: Point{park.X - 5, park.Y}})
	if typ, _ := next(t, lap); typ != msgLeave {
		t.Fatalf("expected leave, got %d", typ)
	}
	if p := getCursorPos(); p != (Point{1915, 580}) {
		t.Fatalf("returned to wrong local point %v", p)
	}
	if c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: Point{1900, 580}}) {
		t.Fatal("local movement must not be blocked")
	}
}

func TestControllerHotkeysAndKeys(t *testing.T) {
	n, lap := testNode(t)
	c := n.ctl
	press := func(vk uint16, up bool) bool { return c.Key(KeyEvent{VK: vk, Up: up}) }

	press(vkLControl, false)
	press(vkLMenu, false)
	if !press(vkF1+1, false) {
		t.Fatal("Ctrl+Alt+F2 not swallowed")
	}
	expectPoint(t, lap, msgEnter, Point{640, 360})
	if !press(vkF1+1, true) {
		t.Fatal("F2 release leaked")
	}
	if !press(vkLMenu, true) {
		t.Fatal("key not captured while remote")
	}
	if typ, _ := next(t, lap); typ != msgKey {
		t.Fatal("key not forwarded")
	}
	press(vkLControl, true)
	next(t, lap)

	press('A', false)
	if typ, b := next(t, lap); typ != msgKey || b[0] != 'A' {
		t.Fatal("letter not forwarded")
	}
	press(vkLControl, false)
	press(vkLMenu, false)
	press(vkF1, false)
	for len(lap.hi) > 0 {
		typ, b := next(t, lap)
		if typ == msgLeave {
			return
		}
		if typ == msgKey && b[0] == 'A' && b[4]&2 == 0 {
			t.Fatal("A was not released on the notebook")
		}
	}
	t.Fatal("Ctrl+Alt+F1 did not return to this machine")
}
