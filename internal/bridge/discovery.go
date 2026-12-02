package bridge

import (
	"bytes"
	"crypto/hmac"
	"encoding/binary"
	"encoding/hex"
	"net"
	"time"

	"iunctio/internal/seal"
)

const beaconMagic = "IUNCBCN\x01"

func encodeBeacon(master []byte, id, name string, port int) []byte {
	idb, _ := hex.DecodeString(id)
	if len(name) > 64 {
		name = name[:64]
	}
	var b bytes.Buffer
	b.WriteString(beaconMagic)
	b.Write(idb)
	binary.Write(&b, binary.BigEndian, uint16(port))
	b.WriteByte(byte(len(name)))
	b.WriteString(name)
	b.Write(seal.BeaconTag(master, b.Bytes()))
	return b.Bytes()
}

func decodeBeacon(master, b []byte) (id, name string, port int, valid, ok bool) {
	head := len(beaconMagic) + 16 + 2 + 1
	if len(b) < head+16 || string(b[:len(beaconMagic)]) != beaconMagic {
		return
	}
	nl := int(b[head-1])
	if len(b) != head+nl+16 {
		return
	}
	body := b[:head+nl]
	id = hex.EncodeToString(b[len(beaconMagic) : len(beaconMagic)+16])
	port = int(binary.BigEndian.Uint16(b[len(beaconMagic)+16:]))
	name = string(b[head : head+nl])
	valid = hmac.Equal(seal.BeaconTag(master, body), b[head+nl:])
	return id, name, port, valid, true
}

func broadcastTargets() []*net.UDPAddr {
	out := []*net.UDPAddr{{IP: net.IPv4bcast, Port: udpPort}}
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagBroadcast == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 == nil || len(ipn.Mask) != net.IPv4len {
				continue
			}
			bc := make(net.IP, 4)
			for i := range bc {
				bc[i] = ip4[i] | ^ipn.Mask[i]
			}
			out = append(out, &net.UDPAddr{IP: bc, Port: udpPort})
		}
	}
	return out
}

func localIPv4() []string {
	var out []string
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				if ip4 := ipn.IP.To4(); ip4 != nil && !ip4.IsLinkLocalUnicast() {
					out = append(out, ip4.String())
				}
			}
		}
	}
	return out
}

func (n *Node) discover() {
	for {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: udpPort})
		if err != nil {
			time.Sleep(3 * time.Second)
			continue
		}
		stop := make(chan struct{})
		go n.beaconLoop(conn, stop)
		buf := make([]byte, 512)
		for {
			k, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				break
			}
			id, name, port, valid, ok := decodeBeacon(n.Master(), buf[:k])
			if !ok || id == n.selfID || port <= 0 {
				continue
			}
			n.onBeacon(id, name, from.IP.String(), port, valid)
		}
		close(stop)
		conn.Close()
		time.Sleep(time.Second)
	}
}

func (n *Node) beaconLoop(conn *net.UDPConn, stop chan struct{}) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		if n.hasKey() {
			msg := encodeBeacon(n.Master(), n.selfID, n.Store.Get().Name, tcpPort)
			for _, dst := range broadcastTargets() {
				conn.WriteToUDP(msg, dst)
			}
		}
		select {
		case <-stop:
			return
		case <-t.C:
		}
	}
}
