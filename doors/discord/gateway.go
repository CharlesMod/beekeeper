// Package discord is beeKeeper's door through a Discord bot: the
// gateway's events in (a message is a person's words), her replies out by
// Discord's REST route. A message from the keeper's own account is the
// owner's word through the door "discord:keeper"; anyone else's is another
// person's, through "discord". Standard library only, with kit/ws for the
// gateway (wss:// by crypto/tls).
package discord

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/CharlesMod/beekeeper/kit/ws"
)

// Message is one message the gateway told of (MESSAGE_CREATE).
type Message struct {
	ID        string `json:"id"`
	ChannelID string `json:"channel_id"`
	GuildID   string `json:"guild_id"` // empty in a direct message
	Content   string `json:"content"`
	Author    struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Bot      bool   `json:"bot"`
	} `json:"author"`
}

type frame struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d,omitempty"`
	S  *int64          `json:"s,omitempty"`
	T  string          `json:"t,omitempty"`
}

// Intents are what the gateway is asked to tell: by default the guild's
// messages, direct messages, and their words. DMIntents is direct messages
// and their words alone, for a bot in no server (a buddy by DM).
var Intents = 1<<9 | 1<<12 | 1<<15

const DMIntents = 1<<12 | 1<<15

// Bot is one bot's connection: the gateway it listens on and the REST
// route it speaks by. Its token is read from an owner-only file and is
// never written anywhere: not to a log, not to an error.
type Bot struct {
	Gateway string // wss:// (Discord's) or ws:// (the stand-in)
	API     string // the REST base, such as https://discord.com/api/v10
	CDN     string // where Discord serves avatars (default https://cdn.discordapp.com)
	token   string
	me      string // the bot's own user id, from READY
	conn    *ws.Conn
	http    *http.Client
	seq     *int64
	// Done is closed when the gateway's connection ends: the event a host
	// exits on, so whatever keeps it running starts it again.
	Done chan struct{}
}

// TokenFrom reads the bot's token from path, which must be the owner's
// alone (no group or other bits): the keeper's secret.
func TokenFrom(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("the token file: %w", err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("the token file %s is readable by others (mode %o); make it the owner's alone (chmod 600)", path, fi.Mode().Perm())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("the token file: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

// Open connects to the gateway, says who the bot is, and calls on for
// each message until the connection ends or ctx is done.
//
// roots, if given, are the certificates a wss:// gateway and an https://
// route are checked against in place of the system's (a stand-in's own).
func Open(ctx context.Context, gateway, api, tokenFile string, on func(Message), roots ...*x509.CertPool) (*Bot, error) {
	tok, err := TokenFrom(tokenFile)
	if err != nil {
		return nil, err
	}
	b := &Bot{Gateway: gateway, API: strings.TrimRight(api, "/"), token: tok, http: http.DefaultClient, Done: make(chan struct{})}
	if len(roots) > 0 {
		b.http = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots[0], MinVersion: tls.VersionTLS12}}}
	}
	conn, err := ws.Dial(ctx, gateway, roots...)
	if err != nil {
		return nil, fmt.Errorf("the gateway: %w", err)
	}
	b.conn = conn
	// Hello: how often the gateway wants a beat.
	var hello struct {
		Interval int `json:"heartbeat_interval"`
	}
	f, err := b.read()
	if err != nil || f.Op != 10 {
		return nil, fmt.Errorf("the gateway said no hello")
	}
	_ = json.Unmarshal(f.D, &hello)
	if err := b.send(2, map[string]any{"token": b.token, "intents": Intents,
		"properties": map[string]string{"os": "linux", "browser": "beekeeper", "device": "beekeeper"}}); err != nil {
		return nil, err
	}
	go b.beat(ctx, time.Duration(hello.Interval)*time.Millisecond)
	go b.listen(ctx, on)
	return b, nil
}

// beat is the gateway's own required beat. The one clock here, and not
// ours to choose: the other side's rule for a stream we started (a
// watchdog for silence, run by Discord), which closes a connection that
// does not beat at the interval its hello gave.
func (b *Bot) beat(ctx context.Context, every time.Duration) {
	if every <= 0 {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if b.send(1, b.seq) != nil {
				return
			}
		}
	}
}

func (b *Bot) listen(ctx context.Context, on func(Message)) {
	defer close(b.Done)
	defer b.conn.Close()
	for ctx.Err() == nil {
		f, err := b.read()
		if err != nil {
			return
		}
		if f.S != nil {
			b.seq = f.S
		}
		switch {
		case f.Op == 1: // the gateway asks for a beat now
			b.send(1, b.seq)
		case f.Op == 0 && f.T == "READY":
			var r struct {
				User struct {
					ID string `json:"id"`
				} `json:"user"`
			}
			_ = json.Unmarshal(f.D, &r)
			b.me = r.User.ID
		case f.Op == 0 && f.T == "MESSAGE_CREATE":
			var m Message
			if json.Unmarshal(f.D, &m) == nil && m.Author.ID != b.me && !m.Author.Bot {
				go on(m)
			}
		}
	}
}

func (b *Bot) read() (frame, error) {
	_, msg, err := b.conn.Read()
	if err != nil {
		return frame{}, err
	}
	var f frame
	err = json.Unmarshal(msg, &f)
	return f, err
}

func (b *Bot) send(op int, d any) error {
	j, _ := json.Marshal(d)
	out, _ := json.Marshal(frame{Op: op, D: j})
	return b.conn.Write(ws.Text, out)
}

// Say posts words to a channel, in pieces of at most 2,000 characters
// (Discord's bound on one message).
func (b *Bot) Say(ctx context.Context, channel, words string) error {
	for _, part := range pieces(words, 2000) {
		body, _ := json.Marshal(map[string]string{"content": part})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.API+"/channels/"+channel+"/messages", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bot "+b.token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := b.http.Do(req)
		if err != nil {
			return fmt.Errorf("posting to channel %s: %w", channel, err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			return fmt.Errorf("posting to channel %s: %s", channel, resp.Status)
		}
	}
	return nil
}

// Typing shows "<bot> is typing" in a channel (POST
// /channels/{id}/typing). Discord keeps it up for about ten seconds, or
// until the bot posts there.
func (b *Bot) Typing(ctx context.Context, channel string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.API+"/channels/"+channel+"/typing", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bot "+b.token)
	resp, err := b.http.Do(req)
	if err != nil {
		return fmt.Errorf("typing in channel %s: %w", channel, err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("typing in channel %s: %s", channel, resp.Status)
	}
	return nil
}

// DM opens (or finds) the direct-message channel with a user, and gives its
// id (POST /users/@me/channels).
func (b *Bot) DM(ctx context.Context, user string) (string, error) {
	body, _ := json.Marshal(map[string]string{"recipient_id": user})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.API+"/users/@me/channels", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bot "+b.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("opening a DM with %s: %w", user, err)
	}
	defer resp.Body.Close()
	var ch struct {
		ID string `json:"id"`
	}
	if resp.StatusCode/100 != 2 || json.NewDecoder(resp.Body).Decode(&ch) != nil || ch.ID == "" {
		return "", fmt.Errorf("opening a DM with %s: %s", user, resp.Status)
	}
	return ch.ID, nil
}

// pieces cuts s into parts of at most n runes, at a line's end where it can.
func pieces(s string, n int) []string {
	var out []string
	r := []rune(strings.TrimSpace(s))
	for len(r) > n {
		cut := n
		for i := n; i > n/2; i-- {
			if r[i-1] == '\n' {
				cut = i
				break
			}
		}
		out = append(out, string(r[:cut]))
		r = r[cut:]
	}
	if len(r) > 0 {
		out = append(out, string(r))
	}
	return out
}
