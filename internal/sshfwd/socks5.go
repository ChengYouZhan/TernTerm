package sshfwd

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

// Minimal RFC 1928 SOCKS5 server (NO AUTH + CONNECT only) for SSH dynamic
// port forwarding (-D). Zero external dependencies.

const (
	socks5Version = 0x05
	socks5NoAuth  = 0x00
	socks5CmdConn = 0x01
	socks5AtypV4  = 0x01
	socks5AtypDom = 0x03
	socks5AtypV6  = 0x04
)

func handleSOCKS5(client net.Conn, dial func(network, addr string) (net.Conn, error)) (net.Conn, error) {
	_ = client.SetDeadline(time.Now().Add(15 * time.Second))

	// 1. Greeting: VER | NMETHODS | METHODS...
	var hdr [2]byte
	if _, err := io.ReadFull(client, hdr[:]); err != nil {
		return nil, err
	}
	if hdr[0] != socks5Version {
		return nil, fmt.Errorf("socks5: unsupported version %d", hdr[0])
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(client, methods); err != nil {
		return nil, err
	}
	noAuthOK := false
	for _, m := range methods {
		if m == socks5NoAuth {
			noAuthOK = true
			break
		}
	}
	if !noAuthOK {
		_, _ = client.Write([]byte{socks5Version, 0xFF})
		return nil, errors.New("socks5: client does not support no-auth")
	}
	if _, err := client.Write([]byte{socks5Version, socks5NoAuth}); err != nil {
		return nil, err
	}

	// 2. Request: VER | CMD | RSV | ATYP | DST.ADDR | DST.PORT
	var req [4]byte
	if _, err := io.ReadFull(client, req[:]); err != nil {
		return nil, err
	}
	if req[0] != socks5Version {
		return nil, fmt.Errorf("socks5: bad request version %d", req[0])
	}
	if req[1] != socks5CmdConn {
		writeSOCKS5Reply(client, 0x07) // command not supported
		return nil, fmt.Errorf("socks5: unsupported command %d", req[1])
	}

	var host string
	switch req[3] {
	case socks5AtypV4:
		var ip [4]byte
		if _, err := io.ReadFull(client, ip[:]); err != nil {
			return nil, err
		}
		host = net.IP(ip[:]).String()
	case socks5AtypDom:
		var ln [1]byte
		if _, err := io.ReadFull(client, ln[:]); err != nil {
			return nil, err
		}
		dom := make([]byte, ln[0])
		if _, err := io.ReadFull(client, dom); err != nil {
			return nil, err
		}
		host = string(dom)
	case socks5AtypV6:
		var ip [16]byte
		if _, err := io.ReadFull(client, ip[:]); err != nil {
			return nil, err
		}
		host = net.IP(ip[:]).String()
	default:
		writeSOCKS5Reply(client, 0x08) // address type not supported
		return nil, fmt.Errorf("socks5: unsupported address type %d", req[3])
	}

	var portBuf [2]byte
	if _, err := io.ReadFull(client, portBuf[:]); err != nil {
		return nil, err
	}
	port := binary.BigEndian.Uint16(portBuf[:])
	target := net.JoinHostPort(host, strconv.Itoa(int(port)))

	remote, err := dial("tcp", target)
	if err != nil {
		writeSOCKS5Reply(client, 0x05) // connection refused / general failure
		return nil, err
	}
	writeSOCKS5Reply(client, 0x00) // succeeded
	_ = client.SetDeadline(time.Time{})
	return remote, nil
}

func writeSOCKS5Reply(w io.Writer, rep byte) {
	// VER=5, REP=rep, RSV=0, ATYP=IPv4, BND.ADDR=0.0.0.0, BND.PORT=0
	_, _ = w.Write([]byte{socks5Version, rep, 0x00, socks5AtypV4, 0, 0, 0, 0, 0, 0})
}
