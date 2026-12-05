package bridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"iunctio/internal/seal"
)

const (
	chunkSize     = 60 << 10
	maxBlob       = 96 << 20
	maxFileCount  = 20000
	keptOffers    = 4
	offerNameShow = 6
)

var errConnectionLost = errors.New("conexão perdida")

type fileEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Dir  bool   `json:"dir,omitempty"`
}

type streamHeader struct {
	SID     uint32      `json:"sid"`
	Kind    string      `json:"kind"`
	Size    int64       `json:"size"`
	Clip    uint32      `json:"clip,omitempty"`
	Entries []fileEntry `json:"entries,omitempty"`
}

type filesOffer struct {
	Clip     uint32   `json:"clip"`
	Names    []string `json:"names"`
	Count    int      `json:"count"`
	Total    int64    `json:"total"`
	TooLarge bool     `json:"tooLarge"`
}

type localOffer struct {
	clip    uint32
	paths   []string
	entries []fileEntry
	roots   map[string]string
}

type pendingFiles struct {
	filesOffer
	peer    string
	fetched bool
	warned  bool
}

type inStream struct {
	h      streamHeader
	from   string
	buf    bytes.Buffer
	dest   string
	idx    int
	f      *os.File
	left   int64
	err    error
	tops   []string
	nfiles int
}

type Clipboard struct {
	n        *Node
	mu       sync.Mutex
	lastHash [32]byte
	sid      atomic.Uint32
	clipSeq  uint32
	offers   []*localOffer
	pending  *pendingFiles
	incoming map[string]map[uint32]*inStream
}

func newClipboard(n *Node) *Clipboard {
	return &Clipboard{n: n, incoming: map[string]map[uint32]*inStream{}}
}

func (cb *Clipboard) remember(kind string, data []byte) bool {
	h := sha256.Sum256(append([]byte(kind+"\x00"), data...))
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if h == cb.lastHash {
		return false
	}
	cb.lastHash = h
	return true
}

func (cb *Clipboard) localText(s string) {
	if s == "" || !cb.n.Store.Get().Clipboard || len(s) > maxBlob {
		return
	}
	cb.pushBlob("text", []byte(s))
}

func (cb *Clipboard) localImage(dib []byte) {
	if len(dib) == 0 || !cb.n.Store.Get().Clipboard || len(dib) > maxBlob {
		return
	}
	cb.pushBlob("image", dib)
}

func (cb *Clipboard) pushBlob(kind string, data []byte) {
	if !cb.remember(kind, data) {
		return
	}
	for _, p := range cb.n.online() {
		go cb.sendBlob(p, kind, data)
	}
}

func sidBytes(sid uint32, rest []byte) []byte {
	b := make([]byte, 4+len(rest))
	binary.BigEndian.PutUint32(b, sid)
	copy(b[4:], rest)
	return b
}

func (cb *Clipboard) sendBlob(p *Peer, kind string, data []byte) {
	sid := cb.sid.Add(1)
	h, _ := json.Marshal(streamHeader{SID: sid, Kind: kind, Size: int64(len(data))})
	if p.sendBulk(msgStreamStart, h) != nil {
		return
	}
	for off := 0; off < len(data); off += chunkSize {
		end := min(off+chunkSize, len(data))
		if p.sendBulk(msgStreamData, sidBytes(sid, data[off:end])) != nil {
			return
		}
	}
	p.sendBulk(msgStreamEnd, sidBytes(sid, nil))
}

func (cb *Clipboard) localFiles(paths []string) {
	s := cb.n.Store.Get()
	if len(paths) == 0 || !s.Files {
		return
	}
	if !cb.remember("files", []byte(strings.Join(paths, "\n"))) {
		return
	}
	limit := int64(s.FileLimitMB) << 20
	entries, roots, total, tooLarge := collectEntries(paths, limit)
	cb.mu.Lock()
	cb.clipSeq++
	off := &localOffer{clip: cb.clipSeq, paths: paths, entries: entries, roots: roots}
	cb.offers = append(cb.offers, off)
	if len(cb.offers) > keptOffers {
		cb.offers = cb.offers[len(cb.offers)-keptOffers:]
	}
	cb.mu.Unlock()
	names := make([]string, 0, offerNameShow)
	for _, p := range paths {
		if len(names) == offerNameShow {
			break
		}
		names = append(names, filepath.Base(p))
	}
	count := 0
	for _, e := range entries {
		if !e.Dir {
			count++
		}
	}
	cb.n.broadcastJSON(msgFilesOffer, filesOffer{Clip: off.clip, Names: names, Count: count, Total: total, TooLarge: tooLarge})
}

func collectEntries(paths []string, limit int64) ([]fileEntry, map[string]string, int64, bool) {
	var entries []fileEntry
	roots := map[string]string{}
	var total int64
	used := map[string]bool{}
	for _, p := range paths {
		base := filepath.Base(p)
		name := base
		for i := 2; used[strings.ToLower(name)]; i++ {
			name = fmt.Sprintf("%s (%d)", base, i)
		}
		used[strings.ToLower(name)] = true
		roots[name] = p
		filepath.WalkDir(p, func(full string, d fs.DirEntry, err error) error {
			if err != nil || len(entries) >= maxFileCount || total > limit {
				return filepath.SkipDir
			}
			rel, rerr := filepath.Rel(p, full)
			if rerr != nil {
				return nil
			}
			rp := filepath.ToSlash(filepath.Join(name, rel))
			if d.IsDir() {
				entries = append(entries, fileEntry{Path: rp, Dir: true})
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil || !info.Mode().IsRegular() {
				return nil
			}
			total += info.Size()
			entries = append(entries, fileEntry{Path: rp, Size: info.Size()})
			return nil
		})
	}
	return entries, roots, total, total > limit || len(entries) >= maxFileCount
}

func (cb *Clipboard) becameActive() {
	cb.mu.Lock()
	pf := cb.pending
	if pf == nil || pf.fetched {
		cb.mu.Unlock()
		return
	}
	if pf.TooLarge {
		warn := !pf.warned
		pf.warned = true
		cb.mu.Unlock()
		if warn {
			notify("Arquivos não transferidos", fmt.Sprintf("%s passa do limite de %d MB definido no Iunctio.", humanBytes(pf.Total), cb.n.Store.Get().FileLimitMB))
		}
		return
	}
	p := cb.n.peer(pf.peer)
	if p == nil || !cb.n.Store.Get().Files {
		cb.mu.Unlock()
		return
	}
	pf.fetched = true
	clip := pf.Clip
	cb.mu.Unlock()
	p.sendJSON(msgFilesRequest, map[string]uint32{"clip": clip})
}

func (cb *Clipboard) peerGone(id string) {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	for _, s := range cb.incoming[id] {
		if s.f != nil {
			s.f.Close()
		}
	}
	delete(cb.incoming, id)
	if cb.pending != nil && cb.pending.peer == id && !cb.pending.fetched {
		cb.pending = nil
	}
}

func (cb *Clipboard) handle(p *Peer, typ byte, b []byte) {
	switch typ {
	case msgFilesOffer:
		var o filesOffer
		if json.Unmarshal(b, &o) == nil {
			cb.mu.Lock()
			cb.pending = &pendingFiles{filesOffer: o, peer: p.id}
			cb.lastHash = [32]byte{}
			cb.mu.Unlock()
		}
	case msgFilesRequest:
		var r struct {
			Clip uint32 `json:"clip"`
		}
		if json.Unmarshal(b, &r) == nil {
			go cb.serveFiles(p, r.Clip)
		}
	case msgStreamStart:
		var h streamHeader
		if json.Unmarshal(b, &h) == nil {
			cb.startStream(p, h)
		}
	case msgStreamData, msgStreamEnd:
		if len(b) < 4 {
			return
		}
		sid := binary.BigEndian.Uint32(b)
		cb.mu.Lock()
		s := cb.incoming[p.id][sid]
		if typ == msgStreamEnd {
			delete(cb.incoming[p.id], sid)
		}
		cb.mu.Unlock()
		if s == nil {
			return
		}
		if typ == msgStreamData {
			s.write(b[4:])
		} else {
			cb.finish(p, s, string(b[4:]))
		}
	}
}

func (cb *Clipboard) startStream(p *Peer, h streamHeader) {
	s := &inStream{h: h, from: p.Name()}
	switch h.Kind {
	case "text", "image":
		if h.Size <= 0 || h.Size > maxBlob {
			return
		}
	case "files":
		cb.mu.Lock()
		ok := cb.pending != nil && cb.pending.peer == p.id && cb.pending.Clip == h.Clip
		cb.mu.Unlock()
		if !ok || !safeEntries(h.Entries) {
			return
		}
		s.dest = uniqueDir(filepath.Join(receivedRoot(), time.Now().Format("20060102-150405")))
		if s.err = os.MkdirAll(s.dest, 0o755); s.err == nil {
			s.err = s.advance()
		}
		s.tops = topLevel(s.dest, h.Entries)
	default:
		return
	}
	cb.mu.Lock()
	if cb.incoming[p.id] == nil {
		cb.incoming[p.id] = map[uint32]*inStream{}
	}
	cb.incoming[p.id][h.SID] = s
	cb.mu.Unlock()
}

func receivedRoot() string {
	return filepath.Join(os.TempDir(), "Iunctio")
}

func clearReceived(keep string) {
	ds, _ := os.ReadDir(receivedRoot())
	for _, d := range ds {
		if full := filepath.Join(receivedRoot(), d.Name()); full != keep {
			os.RemoveAll(full)
		}
	}
}

func safeEntries(es []fileEntry) bool {
	for _, e := range es {
		if e.Path == "" || strings.ContainsAny(e.Path, "\\:*?\"<>|") || e.Size < 0 {
			return false
		}
		if c := path.Clean("/" + e.Path); c != "/"+e.Path || strings.HasPrefix(e.Path, "../") {
			return false
		}
	}
	return true
}

func uniqueDir(p string) string {
	out := p
	for i := 2; ; i++ {
		if _, err := os.Stat(out); os.IsNotExist(err) {
			return out
		}
		out = fmt.Sprintf("%s (%d)", p, i)
	}
}

func topLevel(dest string, es []fileEntry) []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range es {
		top := strings.SplitN(e.Path, "/", 2)[0]
		if !seen[top] {
			seen[top] = true
			out = append(out, filepath.Join(dest, top))
		}
	}
	sort.Strings(out)
	return out
}

func (s *inStream) advance() error {
	for s.idx < len(s.h.Entries) {
		e := s.h.Entries[s.idx]
		target := filepath.Join(s.dest, filepath.FromSlash(e.Path))
		if e.Dir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			s.idx++
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		f, err := os.Create(target)
		if err != nil {
			return err
		}
		s.nfiles++
		if e.Size == 0 {
			f.Close()
			s.idx++
			continue
		}
		s.f, s.left = f, e.Size
		return nil
	}
	return nil
}

func (s *inStream) write(data []byte) {
	if s.err != nil {
		return
	}
	if s.h.Kind != "files" {
		if int64(s.buf.Len()+len(data)) > s.h.Size {
			s.err = seal.ErrBadFrame
			return
		}
		s.buf.Write(data)
		return
	}
	for len(data) > 0 {
		if s.f == nil {
			s.err = seal.ErrBadFrame
			return
		}
		k := int(min(s.left, int64(len(data))))
		if _, err := s.f.Write(data[:k]); err != nil {
			s.err = err
			return
		}
		s.left -= int64(k)
		data = data[k:]
		if s.left == 0 {
			s.f.Close()
			s.f = nil
			s.idx++
			if s.err = s.advance(); s.err != nil {
				return
			}
		}
	}
}

func (cb *Clipboard) finish(p *Peer, s *inStream, remoteErr string) {
	if s.f != nil {
		s.f.Close()
	}
	if remoteErr != "" && s.err == nil {
		s.err = fmt.Errorf("%s", remoteErr)
	}
	switch s.h.Kind {
	case "text":
		if s.err == nil && int64(s.buf.Len()) == s.h.Size {
			cb.remember("text", s.buf.Bytes())
			setClipboardText(s.buf.String())
		}
	case "image":
		if s.err == nil && int64(s.buf.Len()) == s.h.Size {
			cb.remember("image", s.buf.Bytes())
			setClipboardImage(append([]byte(nil), s.buf.Bytes()...))
		}
	case "files":
		if s.err != nil || s.idx < len(s.h.Entries) {
			reason := "transferência interrompida"
			if s.err != nil {
				reason = s.err.Error()
			}
			notify("Falha ao receber arquivos", fmt.Sprintf("De %s: %s.", s.from, reason))
			return
		}
		cb.remember("files", []byte(strings.Join(s.tops, "\n")))
		setClipboardFiles(s.tops)
		clearReceived(s.dest)
		notify("Arquivos prontos para colar", fmt.Sprintf("%d arquivo(s) de %s. Use Ctrl+V onde quiser.", s.nfiles, s.from))
	}
}

func (cb *Clipboard) serveFiles(p *Peer, clip uint32) {
	cb.mu.Lock()
	var off *localOffer
	for _, o := range cb.offers {
		if o.clip == clip {
			off = o
		}
	}
	cb.mu.Unlock()
	sid := cb.sid.Add(1)
	if off == nil {
		h, _ := json.Marshal(streamHeader{SID: sid, Kind: "files", Clip: clip})
		p.sendBulk(msgStreamStart, h)
		p.sendBulk(msgStreamEnd, sidBytes(sid, []byte("os arquivos não estão mais disponíveis")))
		return
	}
	var total int64
	for _, e := range off.entries {
		total += e.Size
	}
	h, _ := json.Marshal(streamHeader{SID: sid, Kind: "files", Size: total, Clip: clip, Entries: off.entries})
	if p.sendBulk(msgStreamStart, h) != nil {
		return
	}
	buf := make([]byte, chunkSize)
	for _, e := range off.entries {
		if e.Dir || e.Size == 0 {
			continue
		}
		if err := sendFile(p, sid, resolveEntry(off.roots, e.Path), e.Size, buf); err != nil {
			p.sendBulk(msgStreamEnd, sidBytes(sid, []byte(err.Error())))
			return
		}
	}
	p.sendBulk(msgStreamEnd, sidBytes(sid, nil))
}

func resolveEntry(roots map[string]string, rel string) string {
	parts := strings.SplitN(rel, "/", 2)
	root := roots[parts[0]]
	if len(parts) == 1 {
		return root
	}
	return filepath.Join(root, filepath.FromSlash(parts[1]))
}

func sendFile(p *Peer, sid uint32, full string, size int64, buf []byte) error {
	f, err := os.Open(full)
	if err != nil {
		return fmt.Errorf("não foi possível abrir %s", filepath.Base(full))
	}
	defer f.Close()
	left := size
	for left > 0 {
		k, err := f.Read(buf[:min(int64(len(buf)), left)])
		if k > 0 {
			if p.sendBulk(msgStreamData, sidBytes(sid, buf[:k])) != nil {
				return errConnectionLost
			}
			left -= int64(k)
		}
		if err == io.EOF && left > 0 {
			return fmt.Errorf("%s mudou durante a cópia", filepath.Base(full))
		}
		if err != nil && err != io.EOF {
			return fmt.Errorf("erro ao ler %s", filepath.Base(full))
		}
	}
	return nil
}

func humanBytes(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%d KB", b>>10)
	}
	return fmt.Sprintf("%d B", b)
}
