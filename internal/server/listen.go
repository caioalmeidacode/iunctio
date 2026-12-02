package server

import (
	"fmt"
	"net"
)

func Listen() (net.Listener, error) {
	for _, p := range []int{47640, 47641, 47642} {
		if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p)); err == nil {
			return ln, nil
		}
	}
	return net.Listen("tcp", "127.0.0.1:0")
}
