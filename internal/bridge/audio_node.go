package bridge

import "sync"

// audioHub lives on every node and plays two roles that never overlap on the
// same link: as a controller it pulls the target machine's sound home and plays
// it locally; as a controlled machine it captures its own output, streams it to
// the controller and mutes its speakers so the sound only comes out where the
// person is sitting.
type audioHub struct {
	n  *Node
	mu sync.Mutex

	// controller side
	jit     *jitterBuffer
	render  *audioRender
	pulling string // target machine id we asked to stream, "" when none

	// controlled side
	capture  *audioCapture
	servedTo string // controller we are streaming to, "" when none
}

func newAudioHub(n *Node) *audioHub { return &audioHub{n: n, jit: newJitterBuffer()} }

// pull is called by the controller when its target machine changes. target is
// "" when control returns to the local machine.
func (h *audioHub) pull(target string) {
	if !h.n.Store.Get().PullAudio {
		target = ""
	}
	h.mu.Lock()
	if target == h.pulling {
		h.mu.Unlock()
		return
	}
	old := h.pulling
	h.pulling = target
	if old != "" {
		if p := h.n.peer(old); p != nil {
			p.send(msgAudioStop, nil)
		}
	}
	if target == "" {
		r := h.render
		h.render = nil
		h.mu.Unlock()
		if r != nil {
			r.stop()
		}
		h.jit.reset()
		return
	}
	if h.render == nil {
		if r, err := startAudioRender(h.jit); err == nil {
			h.render = r
		}
	}
	h.mu.Unlock()
	if p := h.n.peer(target); p != nil {
		p.send(msgAudioStart, nil)
	}
}

func (h *audioHub) feed(b []int16) { h.jit.push(b) }

// serve is called on the controlled machine when the controller asks it to start
// (on=true) or stop streaming its audio.
func (h *audioHub) serve(p *Peer, on bool) {
	h.mu.Lock()
	if on {
		if h.servedTo == p.id {
			h.mu.Unlock()
			return
		}
		h.stopServingLocked()
		h.servedTo = p.id
		ac, err := startAudioCapture(func(s []int16) {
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
				p.sendAudio(buf)
			}
		})
		if err != nil {
			h.servedTo = ""
			h.mu.Unlock()
			return
		}
		h.capture = ac
		h.mu.Unlock()
		muteOutput(true)
		return
	}
	if h.servedTo != p.id {
		h.mu.Unlock()
		return
	}
	h.stopServingLocked()
	h.mu.Unlock()
	muteOutput(false)
}

// stopServing is used when a controller link drops without a clean stop.
func (h *audioHub) stopServing(id string) {
	h.mu.Lock()
	if h.servedTo != id {
		h.mu.Unlock()
		return
	}
	h.stopServingLocked()
	h.mu.Unlock()
	muteOutput(false)
}

// closeAll stops both roles and unmutes, used on shutdown.
func (h *audioHub) closeAll() {
	h.pull("")
	h.mu.Lock()
	serving := h.servedTo != ""
	h.stopServingLocked()
	h.mu.Unlock()
	if serving {
		muteOutput(false)
	}
}

func (h *audioHub) stopServingLocked() {
	c := h.capture
	h.capture = nil
	h.servedTo = ""
	if c != nil {
		go c.stop()
	}
}
