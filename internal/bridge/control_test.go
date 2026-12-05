package bridge

import (
	"net"
	"testing"

	"iunctio/internal/layout"
	"iunctio/internal/store"
)

func testNode(t *testing.T) (*Node, *Peer) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st.Update(func(s *store.Settings) { s.Key = "TESTTESTTESTTEST" })
	n := NewNode(st)
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	lap := &Peer{
		node: n, id: "ffffffffffffffffffffffffffffffff", conn: a, hi: make(chan []byte, 256), lo: make(chan []byte, 8),
		done: make(chan struct{}), name: "Notebook", monitors: []layout.Monitor{{Rect: layout.Rect{X: 0, Y: 0, W: 1280, H: 720}, Primary: true}},
	}
	n.peers[lap.id] = lap
	n.Store.Update(func(s *store.Settings) { s.Layout.Positions[lap.id] = layout.Point{X: 1920, Y: 180} })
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

func expectPoint(t *testing.T, p *Peer, typ byte, want layout.Point) {
	t.Helper()
	got, b := next(t, p)
	pt, _ := decodePoint(b)
	if got != typ || pt != want {
		t.Fatalf("expected %d %v, got %d %v", typ, want, got, pt)
	}
}

func TestControllerCrossesWallsAndReturns(t *testing.T) {
	n, lap := testNode(t)
	c := n.Ctl

	setCursorPos(layout.Point{X: 1919, Y: 100})
	c.RawMouse(4, 0)
	if len(lap.hi) != 0 {
		t.Fatal("crossed above the notebook where the desktop has a wall")
	}

	setCursorPos(layout.Point{X: 1919, Y: 500})
	c.RawMouse(4, 0)
	expectPoint(t, lap, msgEnter, layout.Point{X: 0, Y: 320})
	park := getCursorPos()
	if park != (layout.Point{X: 960, Y: 540}) {
		t.Fatalf("cursor not parked: %v", park)
	}

	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: layout.Point{X: park.X + 30, Y: park.Y}})
	expectPoint(t, lap, msgMove, layout.Point{X: 30, Y: 320})

	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: layout.Point{X: park.X + 150, Y: park.Y}})
	for i := 0; i < 12; i++ {
		c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: layout.Point{X: park.X + 150, Y: park.Y}})
	}
	for len(lap.hi) > 1 {
		next(t, lap)
	}
	expectPoint(t, lap, msgMove, layout.Point{X: 1279, Y: 320})

	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: layout.Point{X: park.X, Y: park.Y - 900}})
	expectPoint(t, lap, msgMove, layout.Point{X: 1279, Y: 0})

	if !c.Mouse(MouseEvent{Msg: wmLButtonDown, Pt: park}) {
		t.Fatal("click not captured while on the notebook")
	}
	if typ, b := next(t, lap); typ != msgButton || b[0] != 0 || b[1] != 1 {
		t.Fatal("button down not forwarded")
	}
	c.Mouse(MouseEvent{Msg: wmLButtonUp, Pt: park})
	next(t, lap)

	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: layout.Point{X: park.X - 1279, Y: park.Y + 400}})
	expectPoint(t, lap, msgMove, layout.Point{X: 0, Y: 400})
	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: layout.Point{X: park.X - 5, Y: park.Y}})
	if typ, _ := next(t, lap); typ != msgLeave {
		t.Fatalf("expected leave, got %d", typ)
	}
	if p := getCursorPos(); p != (layout.Point{X: 1915, Y: 580}) {
		t.Fatalf("returned to wrong local point %v", p)
	}
	if c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: layout.Point{X: 1900, Y: 580}}) {
		t.Fatal("local movement must not be blocked")
	}
}

func TestControllerHotkeysAndKeys(t *testing.T) {
	n, lap := testNode(t)
	c := n.Ctl
	press := func(vk uint16, up bool) bool { return c.Key(KeyEvent{VK: vk, Up: up}) }

	press(vkLControl, false)
	press(vkLMenu, false)
	if !press(vkF1+1, false) {
		t.Fatal("Ctrl+Alt+F2 not swallowed")
	}
	expectPoint(t, lap, msgEnter, layout.Point{X: 640, Y: 360})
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

func TestControllerSendsRelativeMovesWhileGrabbed(t *testing.T) {
	n, lap := testNode(t)
	c := n.Ctl

	setCursorPos(layout.Point{X: 1919, Y: 500})
	c.RawMouse(4, 0)
	expectPoint(t, lap, msgEnter, layout.Point{X: 0, Y: 320})
	park := getCursorPos()

	c.remote(lap, msgCapture, append([]byte{1}, encodePoint(layout.Point{X: 640, Y: 360})...))
	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: layout.Point{X: park.X - 40, Y: park.Y + 7}})
	expectPoint(t, lap, msgMoveRel, layout.Point{X: -40, Y: 7})
	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: layout.Point{X: park.X - 900, Y: park.Y}})
	expectPoint(t, lap, msgMoveRel, layout.Point{X: -900, Y: 0})

	c.remote(lap, msgCapture, append([]byte{0}, encodePoint(layout.Point{X: 3, Y: 200})...))
	c.Mouse(MouseEvent{Msg: wmMouseMove, Pt: layout.Point{X: park.X - 10, Y: park.Y}})
	if typ, _ := next(t, lap); typ != msgLeave {
		t.Fatalf("expected leave after the grab ended, got %d", typ)
	}
}
