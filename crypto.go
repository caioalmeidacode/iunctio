package main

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
	minKeyLength  = 12
	keyAlphabet   = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

var errBadFrame = errors.New("frame inválido")

func normalizeKey(k string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(k) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func generateKey() string {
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

func formatKey(k string) string {
	n := normalizeKey(k)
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

func masterKey(key string) []byte {
	n := normalizeKey(key)
	masterCache.mu.Lock()
	defer masterCache.mu.Unlock()
	if masterCache.val != nil && masterCache.key == n {
		return masterCache.val
	}
	v, err := pbkdf2.Key(sha256.New, n, []byte("iunctio/v1/master"), keyIterations, 32)
	if err != nil {
		panic(err)
	}
	masterCache.key, masterCache.val = n, v
	return v
}

func keyFingerprint(master []byte) string {
	m := hmac.New(sha256.New, master)
	m.Write([]byte("iunctio/v1/fingerprint"))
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

func beaconTag(master, data []byte) []byte {
	m := hmac.New(sha256.New, master)
	m.Write([]byte("iunctio/v1/beacon"))
	m.Write(data)
	return m.Sum(nil)[:16]
}

type sealer struct {
	aead    cipher.AEAD
	counter uint64
}

func newSealer(key []byte) *sealer {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return &sealer{aead: aead}
}

func (s *sealer) nonce() []byte {
	n := make([]byte, s.aead.NonceSize())
	binary.BigEndian.PutUint64(n[len(n)-8:], s.counter)
	s.counter++
	return n
}

func (s *sealer) seal(plain []byte) []byte {
	return s.aead.Seal(nil, s.nonce(), plain, nil)
}

func (s *sealer) open(sealed []byte) ([]byte, error) {
	out, err := s.aead.Open(nil, s.nonce(), sealed, nil)
	if err != nil {
		return nil, errBadFrame
	}
	return out, nil
}

func sessionSealers(master, dialerSalt, listenerSalt []byte, dialer bool) (tx, rx *sealer) {
	salt := append(append([]byte{}, dialerSalt...), listenerSalt...)
	keys, err := hkdf.Key(sha256.New, master, salt, "iunctio/v1/session", 64)
	if err != nil {
		panic(err)
	}
	toListener, toDialer := newSealer(keys[:32]), newSealer(keys[32:])
	if dialer {
		return toListener, toDialer
	}
	return toDialer, toListener
}
