package layout

import "testing"

func deskAndLaptop() World {
	l := Layout{Positions: map[string]Point{"desk": {0, 0}, "lap": {2560, 180}}}
	mons := map[string][]Monitor{
		"desk": {{Rect: Rect{0, 0, 2560, 1440}, Primary: true}},
		"lap":  {{Rect: Rect{0, 0, 1920, 1080}, Primary: true}},
	}
	return BuildWorld("desk", l, mons)
}

func TestEdgeCrossingOnlyWhereScreensTouch(t *testing.T) {
	w := deskAndLaptop()
	s, q, ok := w.EdgeCrossing(Point{2559, 700}, 1, 0)
	if !ok || s.Machine != "lap" || q != (Point{2560, 700}) {
		t.Fatalf("expected crossing into lap, got %v %v %v", s, q, ok)
	}
	if _, _, ok := w.EdgeCrossing(Point{2559, 100}, 1, 0); ok {
		t.Fatal("crossed above the laptop where there is no screen")
	}
	if _, _, ok := w.EdgeCrossing(Point{2559, 1300}, 1, 0); ok {
		t.Fatal("crossed below the laptop where there is no screen")
	}
	if _, _, ok := w.EdgeCrossing(Point{0, 700}, -1, 0); ok {
		t.Fatal("wrapped around the left edge")
	}
	if _, _, ok := w.EdgeCrossing(Point{1200, 700}, 1, 0); ok {
		t.Fatal("crossed from the middle of the screen")
	}
}

func TestStepStopsAtWalls(t *testing.T) {
	w := deskAndLaptop()
	m, p := w.Step("lap", Point{4479, 500}, 40, 0, true)
	if m != "lap" || p != (Point{4479, 500}) {
		t.Fatalf("right wall: %s %v", m, p)
	}
	m, p = w.Step("lap", Point{3000, 181}, 0, -50, true)
	if m != "lap" || p != (Point{3000, 180}) {
		t.Fatalf("top wall: %s %v", m, p)
	}
	m, p = w.Step("lap", Point{2565, 500}, -10, 0, true)
	if m != "desk" || p != (Point{2555, 500}) {
		t.Fatalf("back to desk: %s %v", m, p)
	}
	m, p = w.Step("lap", Point{2565, 500}, -10, 0, false)
	if m != "lap" || p != (Point{2560, 500}) {
		t.Fatalf("dragging must not cross: %s %v", m, p)
	}
	m, p = w.Step("lap", Point{3000, 1259}, 20, 30, true)
	if m != "lap" || p != (Point{3020, 1259}) {
		t.Fatalf("slide along bottom wall: %s %v", m, p)
	}
}

func TestOrderAndPlacement(t *testing.T) {
	w := deskAndLaptop()
	if o := w.Order(); len(o) != 2 || o[0] != "desk" || o[1] != "lap" {
		t.Fatalf("order %v", o)
	}
	l := Layout{Positions: map[string]Point{"desk": {0, 0}}}
	mons := map[string][]Monitor{
		"desk": {{Rect: Rect{-1920, 0, 1920, 1080}}, {Rect: Rect{0, 0, 2560, 1440}, Primary: true}},
		"lap":  {{Rect: Rect{0, 0, 1920, 1080}, Primary: true}},
	}
	if p := PlaceBeside(l, mons, "lap"); p != (Point{2560, 0}) {
		t.Fatalf("placement %v", p)
	}
}

func TestLayoutMerge(t *testing.T) {
	a := Layout{Version: 5, Author: "a", Positions: map[string]Point{"a": {0, 0}, "b": {100, 0}}}
	b := Layout{Version: 9, Author: "b", Positions: map[string]Point{"b": {-100, 0}, "c": {0, 100}}}
	if !b.NewerThan(a) || a.NewerThan(b) {
		t.Fatal("version ordering")
	}
	m := MergeLayouts(b, a)
	if m.Positions["b"] != (Point{-100, 0}) || m.Positions["a"] != (Point{0, 0}) || len(m.Positions) != 3 {
		t.Fatalf("merge %v", m.Positions)
	}
}
