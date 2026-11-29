// Package discord is a stand-in for Discord's gateway and REST route, on
// loopback, so the Discord door can be shown with no Discord: it says
// hello over wss://, takes an identify whose token matches its own (a toy one),
// answers READY, tells of messages it is handed, and keeps the posts made
// to it. It checks the token on every post and never prints it.
package discord

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/CharlesMod/beekeeper/kit/ws"
)

// Post is one message the bot posted.
type Post struct{ Channel, Content string }

// Server is the stand-in.
type Server struct {
	Token   string // the toy token it expects
	BotID   string
	Posts   chan Post     // every post, as it comes
	Ready   chan struct{} // closed once the bot has identified
	mu      sync.Mutex
	conn    *ws.Conn
	seq     int64
	once    sync.Once
	Gateway string         // wss://127.0.0.1:port/gateway
	API     string         // https://127.0.0.1:port/api/v10
	Roots   *x509.CertPool // its own certificate, made at Start
	CDN     string         // https://127.0.0.1:port: where it serves the bot's avatar

	// The bot's own account, as PATCH /users/@me leaves it.
	Username string
	Face     []byte // its avatar's picture, as served
	// RefuseNames: a username change is refused as Discord refuses one
	// made too often.
	RefuseNames bool
	// Changes tells each change made to the account ("avatar", "username").
	Changes chan string
}

// Start listens on a free loopback port, over TLS as Discord does
// (wss:// and https://), with a certificate of its own made now for
// 127.0.0.1; Roots holds it, for the bot to check it against.
func Start(token string) (*Server, error) {
	s := &Server{Token: token, BotID: "900000000000000001", Posts: make(chan Post, 64), Ready: make(chan struct{}),
		Username: "rocky", Changes: make(chan string, 16)}
	cert, roots, err := selfSigned()
	if err != nil {
		return nil, err
	}
	s.Roots = roots
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		return nil, err
	}
	base := "127.0.0.1:" + fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
	s.Gateway, s.API, s.CDN = "wss://"+base+"/gateway", "https://"+base+"/api/v10", "https://"+base
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v10/users/@me", s.me)
	mux.HandleFunc("/avatars/", s.avatar)
	mux.HandleFunc("/gateway", s.gateway)
	mux.HandleFunc("/api/v10/channels/", s.post)
	go http.Serve(l, mux)
	return s, nil
}

func (s *Server) gateway(w http.ResponseWriter, r *http.Request) {
	conn, err := ws.Accept(w, r)
	if err != nil {
		return
	}
	s.send(conn, 10, "", map[string]int{"heartbeat_interval": 41250})
	for {
		_, msg, err := conn.Read()
		if err != nil {
			return
		}
		var f struct {
			Op int `json:"op"`
			D  struct {
				Token string `json:"token"`
			} `json:"d"`
		}
		_ = json.Unmarshal(msg, &f)
		switch f.Op {
		case 1:
			s.send(conn, 11, "", nil)
		case 2:
			if f.D.Token != s.Token {
				conn.Write(ws.Close, nil) // the gateway closes on a bad token (4004)
				return
			}
			s.mu.Lock()
			s.conn = conn
			s.mu.Unlock()
			s.send(conn, 0, "READY", map[string]any{"user": map[string]any{"id": s.BotID, "username": "rocky", "bot": true}})
			s.once.Do(func() { close(s.Ready) })
		}
	}
}

func (s *Server) send(conn *ws.Conn, op int, t string, d any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := map[string]any{"op": op, "d": d}
	if op == 0 {
		s.seq++
		f["s"], f["t"] = s.seq, t
	}
	b, _ := json.Marshal(f)
	conn.Write(ws.Text, b)
}

// Tell tells the bot of a message: from (id, name) in channel.
func (s *Server) Tell(channel, fromID, fromName, words string) {
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	s.send(conn, 0, "MESSAGE_CREATE", map[string]any{"id": fmt.Sprint(s.seq + 1000), "channel_id": channel, "content": words,
		"author": map[string]any{"id": fromID, "username": fromName}})
}

func (s *Server) post(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bot "+s.Token {
		http.Error(w, `{"message": "401: Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	ch := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v10/channels/"), "/messages")
	var m struct {
		Content string `json:"content"`
	}
	_ = json.NewDecoder(r.Body).Decode(&m)
	s.Posts <- Post{Channel: ch, Content: m.Content}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"id": "1", "channel_id": ch, "content": m.Content})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bot "+s.Token {
		http.Error(w, `{"message": "401: Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method == http.MethodPatch {
		var f struct {
			Avatar   *string `json:"avatar"`
			Username *string `json:"username"`
		}
		_ = json.NewDecoder(r.Body).Decode(&f)
		if f.Username != nil {
			if s.RefuseNames {
				http.Error(w, `{"message": "Invalid Form Body", "errors": {"username": {"_errors": [{"code": "USERNAME_RATE_LIMIT", "message": "You are changing your username or Discord Tag too fast. Try again later."}]}}}`, http.StatusBadRequest)
				return
			}
			s.Username = *f.Username
			s.Changes <- "username " + s.Username
		}
		if f.Avatar != nil {
			uri := *f.Avatar
			if i := strings.Index(uri, ";base64,"); i >= 0 {
				s.Face, _ = base64.StdEncoding.DecodeString(uri[i+8:])
			}
			s.Changes <- fmt.Sprintf("avatar %d bytes", len(s.Face))
		}
	}
	av := ""
	if len(s.Face) > 0 {
		av = fmt.Sprintf("%x", sha256.Sum256(s.Face))[:32]
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"id": s.BotID, "username": s.Username, "avatar": av, "bot": true})
}

func (s *Server) avatar(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	face := s.Face
	s.mu.Unlock()
	if len(face) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(face))
	w.Write(face)
}

// Wait gives the next n posts, as they come (an event each, no clock).
func (s *Server) Wait(ctx context.Context, n int) []Post {
	var out []Post
	for len(out) < n {
		select {
		case p := <-s.Posts:
			out = append(out, p)
		case <-ctx.Done():
			return out
		}
	}
	return out
}

// selfSigned makes a certificate for 127.0.0.1, here and now, and a pool
// holding it. A toy: it lives only as long as the stand-in.
func selfSigned() (tls.Certificate, *x509.CertPool, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "stand-in discord"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(c)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool, nil
}
