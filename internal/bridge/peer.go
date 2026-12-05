package bridge

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"nemesis/internal/layout"
	"nemesis/internal/seal"
)

const (
	tcpPort        = 47630
	udpPort        = 47631
	protocolMagic  = "NEMESIS\x01"
	maxFrame       = 1 << 20
	idleTimeout    = 9 * time.Second
	pingInterval   = 2 * time.Second
	handshakeLimit = 6 * time.Second
)

const (
	msgHello byte = iota + 1
	msgMonitors
	msgLayout
	msgPing
	msgPong
	msgBye
	msgEnter
	msgMove
	msgButton
	msgWheel
	msgKey
	msgLeave
	msgTakeover
	msgLock
	msgAwake
	msgStreamStart
	msgStreamData
	msgStreamEnd
	msgFilesOffer
	msgFilesRequest
	msgCapture
	msgMoveRel
	msgAudioStart
	msgAudioData
	msgAudioStop
)

var (
	errWrongKey = errors.New("chave de segurança diferente")
	errSelf     = errors.New("conexão com a própria máquina")
)

type Hello struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Monitors []layout.Monitor `json:"monitors"`
	Layout   layout.Layout    `json:"layout"`
}

type Peer struct {
	node     *Node
	id       string
	addr     string
	dialer   bool
	conn     net.Conn
	tx, rx   *seal.Sealer
	hi, lo   chan []byte
	done     chan struct{}
	once     sync.Once
	since    time.Time
	mu       sync.Mutex
	name     string
	monitors []layout.Monitor
	rtt      time.Duration
}

func writeRaw(w io.Writer, b []byte) error {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(b)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(b)
	return err
}

func readRaw(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 || n > maxFrame+64 {
		return nil, seal.ErrBadFrame
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

func handshake(conn net.Conn, dialer bool, master []byte, selfID string, hello Hello) (Hello, *seal.Sealer, *seal.Sealer, error) {
	conn.SetDeadline(time.Now().Add(handshakeLimit))
	defer conn.SetDeadline(time.Time{})
	idBytes, err := hex.DecodeString(selfID)
	if err != nil || len(idBytes) != 16 {
		return Hello{}, nil, nil, fmt.Errorf("id inválido")
	}
	salt := make([]byte, 32)
	rand.Read(salt)
	open := append(append([]byte(protocolMagic), salt...), idBytes...)
	if _, err := conn.Write(open); err != nil {
		return Hello{}, nil, nil, err
	}
	theirs := make([]byte, len(open))
	if _, err := io.ReadFull(conn, theirs); err != nil {
		return Hello{}, nil, nil, err
	}
	if string(theirs[:len(protocolMagic)]) != protocolMagic {
		return Hello{}, nil, nil, seal.ErrBadFrame
	}
	theirSalt := theirs[len(protocolMagic) : len(protocolMagic)+32]
	theirID := hex.EncodeToString(theirs[len(protocolMagic)+32:])
	if theirID == selfID {
		return Hello{}, nil, nil, errSelf
	}
	dSalt, lSalt := salt, theirSalt
	if !dialer {
		dSalt, lSalt = theirSalt, salt
	}
	tx, rx := seal.SessionSealers(master, dSalt, lSalt, dialer)
	body, _ := json.Marshal(hello)
	if err := writeRaw(conn, tx.Seal(append([]byte{msgHello}, body...))); err != nil {
		return Hello{}, nil, nil, err
	}
	raw, err := readRaw(conn)
	if err != nil {
		return Hello{}, nil, nil, err
	}
	plain, err := rx.Open(raw)
	if err != nil {
		return Hello{}, nil, nil, errWrongKey
	}
	var h Hello
	if plain[0] != msgHello || json.Unmarshal(plain[1:], &h) != nil || h.ID != theirID {
		return Hello{}, nil, nil, seal.ErrBadFrame
	}
	return h, tx, rx, nil
}

func newPeer(n *Node, conn net.Conn, dialer bool, h Hello, tx, rx *seal.Sealer) *Peer {
	return &Peer{
		node: n, id: h.ID, addr: conn.RemoteAddr().String(), dialer: dialer, conn: conn,
		tx: tx, rx: rx, hi: make(chan []byte, 4096), lo: make(chan []byte, 8), done: make(chan struct{}),
		since: time.Now(), name: h.Name, monitors: h.Monitors,
	}
}

func frame(typ byte, payload []byte) []byte {
	b := make([]byte, 1+len(payload))
	b[0] = typ
	copy(b[1:], payload)
	return b
}

func (p *Peer) send(typ byte, payload []byte) {
	select {
	case p.hi <- frame(typ, payload):
	case <-p.done:
	default:
		p.close()
	}
}

func (p *Peer) sendJSON(typ byte, v any) {
	b, err := json.Marshal(v)
	if err == nil {
		p.send(typ, b)
	}
}

// sendAudio queues a frame on the bulk channel but never blocks: if the link is
// backed up the frame is dropped and the listener's jitter buffer rides it out.
func (p *Peer) sendAudio(payload []byte) {
	select {
	case p.lo <- frame(msgAudioData, payload):
	case <-p.done:
	default:
	}
}

func (p *Peer) sendBulk(typ byte, payload []byte) error {
	select {
	case p.lo <- frame(typ, payload):
		return nil
	case <-p.done:
		return net.ErrClosed
	}
}

func (p *Peer) closed() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *Peer) close() {
	p.once.Do(func() {
		close(p.done)
		p.conn.Close()
	})
}

func (p *Peer) writeLoop() {
	w := &bytes.Buffer{}
	write := func(f []byte) bool {
		w.Reset()
		writeRaw(w, p.tx.Seal(f))
		p.conn.SetWriteDeadline(time.Now().Add(idleTimeout))
		_, err := p.conn.Write(w.Bytes())
		return err == nil
	}
	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case f := <-p.hi:
			if !write(f) {
				p.close()
				return
			}
			continue
		case <-p.done:
			return
		default:
		}
		select {
		case f := <-p.hi:
			if !write(f) {
				p.close()
				return
			}
		case f := <-p.lo:
			if !write(f) {
				p.close()
				return
			}
		case <-ping.C:
			var ts [8]byte
			binary.BigEndian.PutUint64(ts[:], uint64(time.Now().UnixNano()))
			if !write(frame(msgPing, ts[:])) {
				p.close()
				return
			}
		case <-p.done:
			return
		}
	}
}

func (p *Peer) readLoop() {
	defer p.close()
	for {
		p.conn.SetReadDeadline(time.Now().Add(idleTimeout))
		raw, err := readRaw(p.conn)
		if err != nil {
			return
		}
		plain, err := p.rx.Open(raw)
		if err != nil || len(plain) == 0 {
			return
		}
		switch plain[0] {
		case msgPing:
			p.send(msgPong, plain[1:])
		case msgPong:
			if len(plain) == 9 {
				sent := int64(binary.BigEndian.Uint64(plain[1:]))
				p.mu.Lock()
				p.rtt = time.Duration(time.Now().UnixNano() - sent)
				p.mu.Unlock()
			}
		case msgBye:
			return
		default:
			p.node.handle(p, plain[0], plain[1:])
		}
	}
}

func (p *Peer) Monitors() []layout.Monitor {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]layout.Monitor(nil), p.monitors...)
}

func (p *Peer) setMonitors(m []layout.Monitor) {
	p.mu.Lock()
	p.monitors = m
	p.mu.Unlock()
}

func (p *Peer) Name() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.name
}

func (p *Peer) RTT() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.rtt
}

func encodePoint(p layout.Point) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint32(b, uint32(p.X))
	binary.LittleEndian.PutUint32(b[4:], uint32(p.Y))
	return b
}

func decodePoint(b []byte) (layout.Point, bool) {
	if len(b) < 8 {
		return layout.Point{}, false
	}
	return layout.Point{X: int32(binary.LittleEndian.Uint32(b)), Y: int32(binary.LittleEndian.Uint32(b[4:]))}, true
}
