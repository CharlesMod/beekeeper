// Package ws is a small websocket (RFC 6455), standard library only: a
// client that dials ws:// or wss:// (TLS from crypto/tls), and the server
// side a stand-in answers on. Text, binary, continuation, ping and close;
// one write at a time, so a reader's pong and a writer's message never
// interleave. It imports nothing but the standard library, so it can move
// to the bees' shared kit as it is (the artist's adapter has the same
// shape in its folder today).
package ws

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

const guid = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// Opcodes.
const (
	More   byte = 0x0
	Text   byte = 0x1
	Binary byte = 0x2
	Close  byte = 0x8
	Ping   byte = 0x9
	Pong   byte = 0xA
)

// Conn is one websocket connection.
type Conn struct {
	c      net.Conn
	r      *bufio.Reader
	client bool // a client masks what it sends
	mu     sync.Mutex
}

// Dial opens a websocket at a ws:// or wss:// URL. A wss:// one is TLS,
// checked for the URL's host against the system's roots, or against roots
// when given (a stand-in's own certificate).
func Dial(ctx context.Context, raw string, roots ...*x509.CertPool) (*Conn, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	host := u.Host
	if u.Port() == "" {
		host += map[string]string{"wss": ":443", "ws": ":80"}[u.Scheme]
	}
	var d net.Dialer
	var c net.Conn
	switch u.Scheme {
	case "ws":
		c, err = d.DialContext(ctx, "tcp", host)
	case "wss":
		cfg := &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12}
		if len(roots) > 0 {
			cfg.RootCAs = roots[0]
		}
		td := tls.Dialer{NetDialer: &d, Config: cfg}
		c, err = td.DialContext(ctx, "tcp", host)
	default:
		return nil, fmt.Errorf("not a websocket address: %s", u.Scheme)
	}
	if err != nil {
		return nil, err
	}
	key := make([]byte, 16)
	rand.Read(key)
	k := base64.StdEncoding.EncodeToString(key)
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", u.RequestURI(), u.Host, k)
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		c.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("Sec-WebSocket-Accept") != accept(k) {
		c.Close()
		return nil, fmt.Errorf("websocket refused: %s", resp.Status)
	}
	return &Conn{c: c, r: r, client: true}, nil
}

// Accept answers a websocket handshake on the server side.
func Accept(w http.ResponseWriter, req *http.Request) (*Conn, error) {
	k := req.Header.Get("Sec-WebSocket-Key")
	if !strings.EqualFold(req.Header.Get("Upgrade"), "websocket") || k == "" {
		http.Error(w, "not a websocket", http.StatusBadRequest)
		return nil, errors.New("not a websocket")
	}
	c, rw, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", accept(k))
	if err := rw.Flush(); err != nil {
		c.Close()
		return nil, err
	}
	return &Conn{c: c, r: rw.Reader}, nil
}

func accept(k string) string {
	h := sha1.Sum([]byte(k + guid))
	return base64.StdEncoding.EncodeToString(h[:])
}

// Read gives the next whole message, text or binary; pings are answered
// on the way. A close, or the connection ending, is io.EOF.
func (s *Conn) Read() (op byte, msg []byte, err error) {
	for {
		fin, o, b, err := s.frame()
		if err != nil {
			return 0, nil, err
		}
		switch o {
		case Ping:
			s.Write(Pong, b)
			continue
		case Pong:
			continue
		case Close:
			s.Write(Close, nil)
			return 0, nil, io.EOF
		case More:
			msg = append(msg, b...)
		default:
			op, msg = o, b
		}
		if fin {
			return op, msg, nil
		}
	}
}

func (s *Conn) frame() (fin bool, op byte, b []byte, err error) {
	var h [2]byte
	if _, err = io.ReadFull(s.r, h[:]); err != nil {
		return
	}
	fin, op = h[0]&0x80 != 0, h[0]&0x0F
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		var x [2]byte
		if _, err = io.ReadFull(s.r, x[:]); err != nil {
			return
		}
		n = uint64(binary.BigEndian.Uint16(x[:]))
	case 127:
		var x [8]byte
		if _, err = io.ReadFull(s.r, x[:]); err != nil {
			return
		}
		n = binary.BigEndian.Uint64(x[:])
	}
	var mask [4]byte
	masked := h[1]&0x80 != 0
	if masked {
		if _, err = io.ReadFull(s.r, mask[:]); err != nil {
			return
		}
	}
	b = make([]byte, n)
	if _, err = io.ReadFull(s.r, b); err != nil {
		return
	}
	if masked {
		for i := range b {
			b[i] ^= mask[i%4]
		}
	}
	return
}

// Write sends one whole message, one writer at a time.
func (s *Conn) Write(op byte, b []byte) error {
	h := []byte{0x80 | op}
	m := byte(0)
	if s.client {
		m = 0x80
	}
	switch n := len(b); {
	case n < 126:
		h = append(h, m|byte(n))
	case n < 1<<16:
		h = append(h, m|126)
		h = binary.BigEndian.AppendUint16(h, uint16(n))
	default:
		h = append(h, m|127)
		h = binary.BigEndian.AppendUint64(h, uint64(n))
	}
	if s.client {
		var mask [4]byte
		rand.Read(mask[:])
		h = append(h, mask[:]...)
		c := make([]byte, len(b))
		for i := range b {
			c[i] = b[i] ^ mask[i%4]
		}
		b = c
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.c.Write(append(h, b...))
	return err
}

// Close ends the connection.
func (s *Conn) Close() error { return s.c.Close() }
