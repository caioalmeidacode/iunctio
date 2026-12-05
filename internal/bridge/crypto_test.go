package bridge

import (
	"net"
	"testing"

	"nemesis/internal/seal"
)

func pipeHandshake(t *testing.T, keyA, keyB string) (error, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	a, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	b, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	defer b.Close()
	idA, idB := "00112233445566778899aabbccddeeff", "ffeeddccbbaa99887766554433221100"
	errs := make(chan error, 1)
	go func() {
		_, tx, rx, err := handshake(b, false, seal.MasterKey(keyB), idB, Hello{ID: idB, Name: "lap"})
		if err == nil {
			plain, oerr := rx.Open(mustRead(t, b))
			if oerr != nil || string(plain) != "ping" {
				t.Error("listener could not read the dialer frame")
			}
			writeRaw(b, tx.Seal([]byte("pong")))
		}
		errs <- err
	}()
	h, tx, rx, err := handshake(a, true, seal.MasterKey(keyA), idA, Hello{ID: idA, Name: "desk"})
	if err == nil {
		if h.Name != "lap" {
			t.Errorf("hello name %q", h.Name)
		}
		writeRaw(a, tx.Seal([]byte("ping")))
		plain, oerr := rx.Open(mustRead(t, a))
		if oerr != nil || string(plain) != "pong" {
			t.Error("dialer could not read the listener frame")
		}
	} else {
		a.Close()
	}
	return err, <-errs
}

func mustRead(t *testing.T, c net.Conn) []byte {
	b, err := readRaw(c)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestHandshakeSameKey(t *testing.T) {
	if e1, e2 := pipeHandshake(t, "abcde-fghij-klmno", "ABCDEFGHIJKLMNO"); e1 != nil || e2 != nil {
		t.Fatalf("handshake failed: %v %v", e1, e2)
	}
}

func TestHandshakeWrongKey(t *testing.T) {
	e1, _ := pipeHandshake(t, "AAAAA-AAAAA-AAAAA", "BBBBB-BBBBB-BBBBB")
	if e1 != errWrongKey {
		t.Fatalf("expected wrong key, got %v", e1)
	}
}

func TestBeacon(t *testing.T) {
	m := seal.MasterKey("KEYKEYKEYKEY")
	id := "00112233445566778899aabbccddeeff"
	b := encodeBeacon(m, id, "Notebook", tcpPort)
	gid, name, port, valid, ok := decodeBeacon(m, b)
	if !ok || !valid || gid != id || name != "Notebook" || port != tcpPort {
		t.Fatalf("decode %v %v %v %v %v", gid, name, port, valid, ok)
	}
	if _, _, _, valid, ok := decodeBeacon(seal.MasterKey("OTHEROTHEROTHER"), b); !ok || valid {
		t.Fatal("beacon accepted with another key")
	}
}

func TestKeyFormat(t *testing.T) {
	k := seal.GenerateKey()
	if len(seal.NormalizeKey(k)) != 20 || seal.FormatKey(seal.NormalizeKey(k)) != k {
		t.Fatalf("key %q", k)
	}
}

func TestSafeEntries(t *testing.T) {
	good := []fileEntry{{Path: "pasta", Dir: true}, {Path: "pasta/a.txt", Size: 3}}
	if !safeEntries(good) {
		t.Fatal("rejected valid entries")
	}
	for _, p := range []string{"../x", "a/../../x", "/abs", "C:/x", "a\\b", "a//b"} {
		if safeEntries([]fileEntry{{Path: p}}) {
			t.Fatalf("accepted %q", p)
		}
	}
}
