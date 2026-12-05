package seal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"strings"
	"sync"
)

const (
	keyIterations = 210000
	MinKeyLength  = 12
	keyAlphabet   = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

var ErrBadFrame = errors.New("frame inválido")

func NormalizeKey(k string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(k) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func GenerateKey() string {
	buf := make([]byte, 20)
	rand.Read(buf)
	var b strings.Builder
	for i, v := range buf {
		if i > 0 && i%5 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(keyAlphabet[int(v)%len(keyAlphabet)])
	}
	return b.String()
}

func FormatKey(k string) string {
	n := NormalizeKey(k)
	var b strings.Builder
	for i, r := range n {
		if i > 0 && i%5 == 0 {
			b.WriteByte('-')
		}
		b.WriteRune(r)
	}
	return b.String()
}

var masterCache struct {
	mu  sync.Mutex
	key string
	val []byte
}

func MasterKey(key string) []byte {
	n := NormalizeKey(key)
	masterCache.mu.Lock()
	defer masterCache.mu.Unlock()
	if masterCache.val != nil && masterCache.key == n {
		return masterCache.val
	}
	v, err := pbkdf2.Key(sha256.New, n, []byte("nemesis/v1/master"), keyIterations, 32)
	if err != nil {
		panic(err)
	}
	masterCache.key, masterCache.val = n, v
	return v
}

func KeyFingerprint(master []byte) string {
	m := hmac.New(sha256.New, master)
	m.Write([]byte("nemesis/v1/fingerprint"))
	s := m.Sum(nil)
	const hex = "0123456789ABCDEF"
	out := make([]byte, 0, 9)
	for i, b := range s[:4] {
		if i == 2 {
			out = append(out, ' ')
		}
		out = append(out, hex[b>>4], hex[b&15])
	}
	return string(out)
}

func BeaconTag(master, data []byte) []byte {
	m := hmac.New(sha256.New, master)
	m.Write([]byte("nemesis/v1/beacon"))
	m.Write(data)
	return m.Sum(nil)[:16]
}

type Sealer struct {
	aead    cipher.AEAD
	counter uint64
}

func newSealer(key []byte) *Sealer {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return &Sealer{aead: aead}
}

func (s *Sealer) nonce() []byte {
	n := make([]byte, s.aead.NonceSize())
	binary.BigEndian.PutUint64(n[len(n)-8:], s.counter)
	s.counter++
	return n
}

func (s *Sealer) Seal(plain []byte) []byte {
	return s.aead.Seal(nil, s.nonce(), plain, nil)
}

func (s *Sealer) Open(sealed []byte) ([]byte, error) {
	out, err := s.aead.Open(nil, s.nonce(), sealed, nil)
	if err != nil {
		return nil, ErrBadFrame
	}
	return out, nil
}

func SessionSealers(master, dialerSalt, listenerSalt []byte, dialer bool) (tx, rx *Sealer) {
	salt := append(append([]byte{}, dialerSalt...), listenerSalt...)
	keys, err := hkdf.Key(sha256.New, master, salt, "nemesis/v1/session", 64)
	if err != nil {
		panic(err)
	}
	toListener, toDialer := newSealer(keys[:32]), newSealer(keys[32:])
	if dialer {
		return toListener, toDialer
	}
	return toDialer, toListener
}
