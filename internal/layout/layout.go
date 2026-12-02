package layout

import (
	"sort"
)

type Point struct {
	X int32 `json:"x"`
	Y int32 `json:"y"`
}

type Rect struct {
	X int32 `json:"x"`
	Y int32 `json:"y"`
	W int32 `json:"w"`
	H int32 `json:"h"`
}

func (r Rect) Contains(p Point) bool {
	return p.X >= r.X && p.Y >= r.Y && p.X < r.X+r.W && p.Y < r.Y+r.H
}

func (r Rect) Clamp(p Point) Point {
	return Point{clamp32(p.X, r.X, r.X+r.W-1), clamp32(p.Y, r.Y, r.Y+r.H-1)}
}

func (r Rect) Center() Point { return Point{r.X + r.W/2, r.Y + r.H/2} }

func (r Rect) Offset(p Point) Rect { return Rect{r.X + p.X, r.Y + p.Y, r.W, r.H} }

func (r Rect) distanceTo(p Point) int64 {
	c := r.Clamp(p)
	dx, dy := int64(c.X-p.X), int64(c.Y-p.Y)
	return dx*dx + dy*dy
}

func clamp32(v, lo, hi int32) int32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type Monitor struct {
	Rect
	Primary bool `json:"primary"`
}

type Layout struct {
	Version   int64            `json:"version"`
	Author    string           `json:"author"`
	Positions map[string]Point `json:"positions"`
}

func (l Layout) Clone() Layout {
	c := Layout{Version: l.Version, Author: l.Author, Positions: make(map[string]Point, len(l.Positions))}
	for k, v := range l.Positions {
		c.Positions[k] = v
	}
	return c
}

func (l Layout) NewerThan(o Layout) bool {
	if l.Version != o.Version {
		return l.Version > o.Version
	}
	return l.Author < o.Author
}

func MergeLayouts(winner, loser Layout) Layout {
	out := winner.Clone()
	for id, p := range loser.Positions {
		if _, ok := out.Positions[id]; !ok {
			out.Positions[id] = p
		}
	}
	return out
}

func PlaceBeside(l Layout, mons map[string][]Monitor, id string) Point {
	first := true
	var right, top int32
	for other, pos := range l.Positions {
		if other == id {
			continue
		}
		for _, m := range mons[other] {
			r := m.Rect.Offset(pos)
			if first || r.X+r.W > right {
				right = r.X + r.W
			}
			if first || r.Y < top {
				top = r.Y
			}
			first = false
		}
	}
	if first {
		return Point{}
	}
	minX, minY := int32(0), int32(0)
	for i, m := range mons[id] {
		if i == 0 || m.X < minX {
			minX = m.X
		}
		if i == 0 || m.Y < minY {
			minY = m.Y
		}
	}
	return Point{right - minX, top - minY}
}

type Screen struct {
	Machine string
	Rect    Rect
	Primary bool
}

type World struct {
	self    string
	screens []Screen
	pos     map[string]Point
}

func BuildWorld(self string, l Layout, mons map[string][]Monitor) World {
	w := World{self: self, pos: map[string]Point{}}
	ids := make([]string, 0, len(mons))
	for id := range mons {
		if _, ok := l.Positions[id]; ok || id == self {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		if (ids[i] == self) != (ids[j] == self) {
			return ids[i] == self
		}
		return ids[i] < ids[j]
	})
	for _, id := range ids {
		pos := l.Positions[id]
		w.pos[id] = pos
		for _, m := range mons[id] {
			w.screens = append(w.screens, Screen{Machine: id, Rect: m.Rect.Offset(pos), Primary: m.Primary})
		}
	}
	return w
}

func (w World) ToLocal(machine string, p Point) Point {
	o := w.pos[machine]
	return Point{p.X - o.X, p.Y - o.Y}
}

func (w World) toWorld(machine string, p Point) Point {
	o := w.pos[machine]
	return Point{p.X + o.X, p.Y + o.Y}
}

func (w World) at(p Point) (Screen, bool) {
	for _, s := range w.screens {
		if s.Rect.Contains(p) {
			return s, true
		}
	}
	return Screen{}, false
}

func (w World) machineAt(machine string, p Point) (Screen, bool) {
	for _, s := range w.screens {
		if s.Machine == machine && s.Rect.Contains(p) {
			return s, true
		}
	}
	return Screen{}, false
}

func (w World) nearestOf(machine string, p Point) (Screen, bool) {
	var best Screen
	found := false
	var bestD int64
	for _, s := range w.screens {
		if s.Machine != machine {
			continue
		}
		if d := s.Rect.distanceTo(p); !found || d < bestD {
			best, bestD, found = s, d, true
		}
	}
	return best, found
}

func (w World) Has(machine string) bool {
	_, ok := w.nearestOf(machine, Point{})
	return ok
}

func (w World) PrimaryCenter(machine string) (Point, bool) {
	var fallback Screen
	found := false
	for _, s := range w.screens {
		if s.Machine != machine {
			continue
		}
		if s.Primary {
			return s.Rect.Center(), true
		}
		if !found {
			fallback, found = s, true
		}
	}
	return fallback.Rect.Center(), found
}

func (w World) EdgeCrossing(local Point, dx, dy int32) (Screen, Point, bool) {
	p := w.toWorld(w.self, local)
	var probes []Point
	if dx > 0 {
		probes = append(probes, Point{p.X + 1, p.Y})
	} else if dx < 0 {
		probes = append(probes, Point{p.X - 1, p.Y})
	}
	if dy > 0 {
		probes = append(probes, Point{p.X, p.Y + 1})
	} else if dy < 0 {
		probes = append(probes, Point{p.X, p.Y - 1})
	}
	for _, q := range probes {
		if s, ok := w.at(q); ok && s.Machine != w.self {
			return s, q, true
		}
	}
	return Screen{}, Point{}, false
}

func (w World) Step(current string, from Point, dx, dy int32, cross bool) (string, Point) {
	to := Point{from.X + dx, from.Y + dy}
	if _, ok := w.machineAt(current, to); ok {
		return current, to
	}
	if cross {
		if s, ok := w.at(to); ok {
			return s.Machine, to
		}
	}
	home, ok := w.machineAt(current, from)
	if !ok {
		if home, ok = w.nearestOf(current, from); !ok {
			return current, from
		}
	}
	return current, home.Rect.Clamp(to)
}

func (w World) Order() []string {
	type entry struct {
		id   string
		x, y int32
	}
	seen := map[string]*entry{}
	var list []*entry
	for _, s := range w.screens {
		e := seen[s.Machine]
		if e == nil {
			e = &entry{id: s.Machine, x: s.Rect.X, y: s.Rect.Y}
			seen[s.Machine] = e
			list = append(list, e)
		}
		if s.Rect.X < e.x {
			e.x = s.Rect.X
		}
		if s.Rect.Y < e.y {
			e.y = s.Rect.Y
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].x != list[j].x {
			return list[i].x < list[j].x
		}
		return list[i].y < list[j].y
	})
	ids := make([]string, len(list))
	for i, e := range list {
		ids[i] = e.id
	}
	return ids
}
