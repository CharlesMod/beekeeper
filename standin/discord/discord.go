// Package discord is a stand-in for Discord's gateway and REST route, on
// loopback, so the Discord door can be shown with no Discord: it says
// hello, takes an identify whose token matches its own (a toy one),
// answers READY, tells of messages it is handed, and keeps the posts made
// to it. It checks the token on every post and never prints it.
package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/CharlesMod/bees/artist/adapters/comfy"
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
	ws      *comfy.WS
	seq     int64
	once    sync.Once
	Gateway string // ws://127.0.0.1:port/gateway
	API     string // http://127.0.0.1:port/api/v10
}

// Start listens on a free loopback port.
func Start(token string) (*Server, error) {
	s := &Server{Token: token, BotID: "900000000000000001", Posts: make(chan Post, 64), Ready: make(chan struct{})}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	base := "127.0.0.1:" + fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
	s.Gateway, s.API = "ws://"+base+"/gateway", "http://"+base+"/api/v10"
	mux := http.NewServeMux()
	mux.HandleFunc("/gateway", s.gateway)
	mux.HandleFunc("/api/v10/channels/", s.post)
	go http.Serve(l, mux)
	return s, nil
}

func (s *Server) gateway(w http.ResponseWriter, r *http.Request) {
	ws, err := comfy.AcceptWS(w, r)
	if err != nil {
		return
	}
	s.send(ws, 10, "", map[string]int{"heartbeat_interval": 41250})
	for {
		_, msg, err := ws.Read()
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
			s.send(ws, 11, "", nil)
		case 2:
			if f.D.Token != s.Token {
				ws.Write(0x8, nil) // the gateway closes on a bad token (4004)
				return
			}
			s.mu.Lock()
			s.ws = ws
			s.mu.Unlock()
			s.send(ws, 0, "READY", map[string]any{"user": map[string]any{"id": s.BotID, "username": "rocky", "bot": true}})
			s.once.Do(func() { close(s.Ready) })
		}
	}
}

func (s *Server) send(ws *comfy.WS, op int, t string, d any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := map[string]any{"op": op, "d": d}
	if op == 0 {
		s.seq++
		f["s"], f["t"] = s.seq, t
	}
	b, _ := json.Marshal(f)
	ws.Write(0x1, b)
}

// Tell tells the bot of a message: from (id, name) in channel.
func (s *Server) Tell(channel, fromID, fromName, words string) {
	s.mu.Lock()
	ws := s.ws
	s.mu.Unlock()
	s.send(ws, 0, "MESSAGE_CREATE", map[string]any{"id": fmt.Sprint(s.seq + 1000), "channel_id": channel, "content": words,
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
