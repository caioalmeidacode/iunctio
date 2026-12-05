package bridge

import "sync"

// audioHub makes the machines share one set of speakers. A machine with
// "pull audio" on (the one the person sits at) continuously pulls every
// connected machine's sound and plays it locally; the others stream their sound
// to it and mute their own output, so all sound comes out where the person is.
//
// A machine that is pulling never also streams: whoever collects the sound keeps
// its own speakers, so two machines both set to pull simply keep their own sound
// instead of muting each other.
type audioHub struct {
	n  *Node
	mu sync.Mutex

	// sink side (this machine pulls and plays)
	jit    *jitterBuffer
	render *audioRender
	pulled map[string]bool

	// source side (this machine streams and mutes)
	capture *audioCapture
	served  map[string]bool
}

func newAudioHub(n *Node) *audioHub {
	return &audioHub{n: n, jit: newJitterBuffer(), pulled: map[string]bool{}, served: map[string]bool{}}
}

func (h *audioHub) wantsPull() bool { return h.n.Store.Get().PullAudio }

// peerUp is called when a peer connects. If we collect sound, start pulling it.
func (h *audioHub) peerUp(p *Peer) {
	if h.wantsPull() {
		h.startPull(p)
	}
}

// peerDown is called when a peer disconnects, from either role.
func (h *audioHub) peerDown(id string) {
	h.stopPull(id)
	h.stopServe(id)
}

// settingChanged is called after the pull-audio option is toggled.
func (h *audioHub) settingChanged() {
	if h.wantsPull() {
		// We are now a sink: stop any streaming we were doing, then pull everyone.
		for _, p := range h.n.online() {
			h.stopServe(p.id)
			h.startPull(p)
		}
		return
	}
	for _, p := range h.n.online() {
		h.stopPull(p.id)
	}
}

func (h *audioHub) startPull(p *Peer) {
	h.mu.Lock()
	if h.pulled[p.id] {
		h.mu.Unlock()
		return
	}
	h.pulled[p.id] = true
	if h.render == nil {
		if r, err := startAudioRender(h.jit); err == nil {
			h.render = r
		}
	}
	h.mu.Unlock()
	p.send(msgAudioStart, nil)
}

func (h *audioHub) stopPull(id string) {
	h.mu.Lock()
	if !h.pulled[id] {
		h.mu.Unlock()
		return
	}
	delete(h.pulled, id)
	var r *audioRender
	if len(h.pulled) == 0 {
		r = h.render
		h.render = nil
	}
	h.mu.Unlock()
	if p := h.n.peer(id); p != nil {
		p.send(msgAudioStop, nil)
	}
	if r != nil {
		r.stop()
		h.jit.reset()
	}
}

func (h *audioHub) feed(b []int16) { h.jit.push(b) }

// serve handles a controller's request to stream this machine's sound (on=true)
// or to stop. A machine that pulls its own mix ignores the request so it keeps
// its speakers.
func (h *audioHub) serve(p *Peer, on bool) {
	if on && h.wantsPull() {
		return
	}
	h.mu.Lock()
	if on {
		if h.served[p.id] {
			h.mu.Unlock()
			return
		}
		h.served[p.id] = true
		first := h.capture == nil
		if first {
			ac, err := startAudioCapture(h.broadcast)
			if err != nil {
				delete(h.served, p.id)
				h.mu.Unlock()
				return
			}
			h.capture = ac
		}
		h.mu.Unlock()
		if first {
			muteOutput(true)
		}
		return
	}
	last := h.stopServeLocked(p.id)
	h.mu.Unlock()
	if last {
		muteOutput(false)
	}
}

func (h *audioHub) stopServe(id string) {
	h.mu.Lock()
	last := h.stopServeLocked(id)
	h.mu.Unlock()
	if last {
		muteOutput(false)
	}
}

// stopServeLocked drops one controller and reports whether that was the last, in
// which case capture stops and the caller must unmute.
func (h *audioHub) stopServeLocked(id string) bool {
	if !h.served[id] {
		return false
	}
	delete(h.served, id)
	if len(h.served) > 0 || h.capture == nil {
		return false
	}
	c := h.capture
	h.capture = nil
	go c.stop()
	return true
}

// broadcast sends one captured block, chunked, to every controller pulling us.
func (h *audioHub) broadcast(s []int16) {
	h.mu.Lock()
	ids := make([]string, 0, len(h.served))
	for id := range h.served {
		ids = append(ids, id)
	}
	h.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	for off := 0; off < len(s); off += audioChunk * audioCh {
		end := off + audioChunk*audioCh
		if end > len(s) {
			end = len(s)
		}
		buf := make([]byte, (end-off)*2)
		for i, v := range s[off:end] {
			buf[i*2] = byte(v)
			buf[i*2+1] = byte(v >> 8)
		}
		for _, id := range ids {
			if p := h.n.peer(id); p != nil {
				p.sendAudio(buf)
			}
		}
	}
}

// closeAll stops both roles and unmutes, used on shutdown.
func (h *audioHub) closeAll() {
	h.mu.Lock()
	for id := range h.pulled {
		if p := h.n.peer(id); p != nil {
			p.send(msgAudioStop, nil)
		}
	}
	h.pulled = map[string]bool{}
	r := h.render
	h.render = nil
	serving := h.capture != nil
	c := h.capture
	h.capture = nil
	h.served = map[string]bool{}
	h.mu.Unlock()
	if r != nil {
		r.stop()
	}
	if c != nil {
		c.stop()
	}
	if serving {
		muteOutput(false)
	}
}
