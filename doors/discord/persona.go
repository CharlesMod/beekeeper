package discord

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg" // a face may be a JPEG
	_ "image/png"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"

	"github.com/CharlesMod/beekeeper/keeper"
)

// Look is where the Messenger's one face and name are kept, for the bot to
// wear the same (the one-soul rule): her avatar in the Hive's honey, named
// by the page folder's avatar.json, and her name on her persona card.
type Look struct {
	// Hive is the frame's home: <Hive>/page/avatar.json names her avatar
	// ({"honey": sha256 hex, "type"}), <Hive>/honey.sock serves its bytes.
	// Empty: no Hive to read from, and the bot's avatar is left alone.
	Hive string
	// Card is her persona card (persona.json): the bot's username follows
	// its name. Empty: the username is left alone.
	Card string
	// State is where the door keeps what it last set (look.json).
	State string
	// Watching, if not nil, is closed once the files are watched; Worn,
	// if not nil, is told why after each time her look is worn.
	Watching chan struct{}
	Worn     chan string
}

type lookRecord struct {
	Avatar string `json:"avatar"` // the honey name last worn
}

// Follow has the bot wear her face and name: once now, and again each time
// avatar.json or her card is written (a file changed: the event; never a
// timer, as Discord allows a change of avatar or name only a few times an
// hour). It returns when ctx ends.
func (d *Door) Follow(ctx context.Context, l Look) {
	var mu sync.Mutex
	wear := func(why string) {
		mu.Lock()
		defer mu.Unlock()
		d.wearFace(ctx, l, why)
		d.wearName(ctx, l, why)
		if l.Worn != nil {
			l.Worn <- why
		}
	}
	wear("start")
	var dirs []string
	names := map[string]bool{}
	if l.Hive != "" {
		dirs = append(dirs, filepath.Join(l.Hive, "page"))
		names["avatar.json"] = true
	}
	if l.Card != "" {
		dirs = append(dirs, filepath.Dir(l.Card))
		names[filepath.Base(l.Card)] = true
	}
	if len(dirs) == 0 {
		return
	}
	changed, err := watch(ctx, dirs, names)
	if err != nil {
		fmt.Println("[discord] her face and name are not followed:", err)
		return
	}
	if l.Watching != nil {
		close(l.Watching)
	}
	for name := range changed {
		wear(name + " changed")
	}
}

func (d *Door) wearFace(ctx context.Context, l Look, why string) {
	if l.Hive == "" {
		if why == "start" {
			fmt.Println("[discord] started with no Hive to read her face from (-hive): the bot's avatar is left alone")
		}
		return
	}
	var a struct{ Honey, Type string }
	b, err := os.ReadFile(filepath.Join(l.Hive, "page", "avatar.json"))
	if err != nil || json.Unmarshal(b, &a) != nil || a.Honey == "" {
		fmt.Println("[discord] the Hive keeps no avatar for her yet: the bot's avatar is left alone")
		return
	}
	rec := readLook(l.State)
	if a.Honey == rec.Avatar {
		fmt.Printf("[discord] her face is honey %.12s, as the bot already wears (%s): nothing set\n", a.Honey, why)
		return
	}
	face, err := honeyGet(ctx, filepath.Join(l.Hive, "honey.sock"), a.Honey)
	if err != nil {
		fmt.Println("[discord] her face could not be read from honey:", err)
		return
	}
	if rec.Avatar == "" {
		// Never set by this door: Discord's own copy of its avatar is
		// re-encoded, so the pictures are compared, not the bytes.
		if me, err := d.Bot.Me(ctx); err == nil && me.Avatar != "" {
			if now, err := d.Bot.Face(ctx, me); err == nil && sameFace(face, now) {
				rec.Avatar = a.Honey
				writeLook(l.State, rec)
				fmt.Printf("[discord] her face in honey %.12s is already the bot's avatar: nothing set\n", a.Honey)
				return
			}
		}
	}
	typ := a.Type
	if typ == "" {
		typ = http.DetectContentType(face)
	}
	uri := "data:" + typ + ";base64," + base64.StdEncoding.EncodeToString(face)
	if err := d.Bot.SetMe(ctx, map[string]any{"avatar": uri}); err != nil {
		// A refusal (Discord's limit on avatar changes) is said and left:
		// the next change of her face, or the next start, asks again.
		fmt.Printf("[discord] the bot's avatar was not set to honey %.12s: %v (asked again on the next change or start)\n", a.Honey, err)
		return
	}
	rec.Avatar = a.Honey
	writeLook(l.State, rec)
	fmt.Printf("[discord] the bot's avatar set to her face, honey %.12s (%s)\n", a.Honey, why)
}

func (d *Door) wearName(ctx context.Context, l Look, why string) {
	if l.Card == "" {
		return
	}
	c, err := keeper.LoadCard(l.Card, "")
	if err != nil || c.Name == "" {
		fmt.Println("[discord] her card gives no name: the bot's username is left alone")
		return
	}
	me, err := d.Bot.Me(ctx)
	if err != nil {
		fmt.Println("[discord] the bot's own name could not be read:", err)
		return
	}
	if me.Username == c.Name {
		if why != "start" {
			fmt.Printf("[discord] her name is %s, as the bot's already is: nothing set\n", c.Name)
		}
		return
	}
	if err := d.Bot.SetMe(ctx, map[string]any{"username": c.Name}); err != nil {
		// Discord refuses a name changed too often (or taken): the bot
		// keeps its old name, and the next change of her card or the next
		// start asks again.
		fmt.Printf("[discord] the bot's username was not changed from %s to %s: %v (asked again on the next change or start)\n", me.Username, c.Name, err)
		return
	}
	fmt.Printf("[discord] the bot's username changed from %s to %s, her name (%s)\n", me.Username, c.Name, why)
}

// Me is the bot's own account as Discord says it.
type Me struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Avatar   string `json:"avatar"` // Discord's hash of its avatar, not honey's
}

// Me reads the bot's own account (GET /users/@me).
func (b *Bot) Me(ctx context.Context) (Me, error) {
	var me Me
	resp, err := b.rest(ctx, http.MethodGet, b.API+"/users/@me", nil)
	if err != nil {
		return me, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return me, fmt.Errorf("reading the bot's account: %s", resp.Status)
	}
	return me, json.NewDecoder(resp.Body).Decode(&me)
}

// SetMe changes the bot's own account (PATCH /users/@me): its avatar (a
// data URI) or its username. Discord's refusal is the error, with its
// words.
func (b *Bot) SetMe(ctx context.Context, fields map[string]any) error {
	body, _ := json.Marshal(fields)
	resp, err := b.rest(ctx, http.MethodPatch, b.API+"/users/@me", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		said, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("Discord answered %s: %s", resp.Status, bytes.TrimSpace(said))
	}
	return nil
}

// Face is the bot's avatar as Discord serves it now.
func (b *Bot) Face(ctx context.Context, me Me) ([]byte, error) {
	cdn := b.CDN
	if cdn == "" {
		cdn = "https://cdn.discordapp.com"
	}
	resp, err := b.rest(ctx, http.MethodGet, cdn+"/avatars/"+me.ID+"/"+me.Avatar+".png?size=256", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("the bot's avatar: %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

// rest is one call with the bot's token in its header (never printed).
func (b *Bot) rest(ctx context.Context, method, url string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bot "+b.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return b.http.Do(req)
}

// honeyGet reads a blob from the frame's local honey (GET /get/NAME on its
// owner-only unix socket).
func honeyGet(ctx context.Context, sock, name string) ([]byte, error) {
	c := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://honey/get/"+name, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("honey answered %s for %.12s", resp.Status, name)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

// sameFace says two pictures are the same face: decoded, laid on a 32 by
// 32 grid, and alike to within a little on every channel (Discord
// re-encodes and resizes what it is given).
func sameFace(a, b []byte) bool {
	ia, _, err1 := image.Decode(bytes.NewReader(a))
	ib, _, err2 := image.Decode(bytes.NewReader(b))
	if err1 != nil || err2 != nil {
		return false
	}
	const n = 32
	var diff, count float64
	ra, rb := ia.Bounds(), ib.Bounds()
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			pa := ia.At(ra.Min.X+(2*x+1)*ra.Dx()/(2*n), ra.Min.Y+(2*y+1)*ra.Dy()/(2*n))
			pb := ib.At(rb.Min.X+(2*x+1)*rb.Dx()/(2*n), rb.Min.Y+(2*y+1)*rb.Dy()/(2*n))
			r1, g1, b1, _ := pa.RGBA()
			r2, g2, b2, _ := pb.RGBA()
			for _, d := range [3]float64{float64(r1) - float64(r2), float64(g1) - float64(g2), float64(b1) - float64(b2)} {
				if d < 0 {
					d = -d
				}
				diff += d / 257
				count++
			}
		}
	}
	return diff/count < 12
}

func readLook(state string) lookRecord {
	var r lookRecord
	if b, err := os.ReadFile(filepath.Join(state, "look.json")); err == nil {
		_ = json.Unmarshal(b, &r)
	}
	return r
}

func writeLook(state string, r lookRecord) {
	b, _ := json.Marshal(r)
	_ = os.MkdirAll(state, 0o700)
	_ = os.WriteFile(filepath.Join(state, "look.json"), b, 0o600)
}

// watch tells the name of each file in names written or moved into one of
// dirs (inotify: the kernel's word that a file changed).
func watch(ctx context.Context, dirs []string, names map[string]bool) (<-chan string, error) {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("inotify: %w", err)
	}
	for _, dir := range dirs {
		if _, err := syscall.InotifyAddWatch(fd, dir, syscall.IN_CLOSE_WRITE|syscall.IN_MOVED_TO); err != nil {
			syscall.Close(fd)
			return nil, fmt.Errorf("watching %s: %w", dir, err)
		}
	}
	out := make(chan string)
	f := os.NewFile(uintptr(fd), "inotify")
	go func() { <-ctx.Done(); f.Close() }()
	go func() {
		defer close(out)
		buf := make([]byte, 64<<10)
		for {
			n, err := f.Read(buf)
			if err != nil {
				return
			}
			for i := 0; i+syscall.SizeofInotifyEvent <= n; {
				ev := (*syscall.InotifyEvent)(unsafe.Pointer(&buf[i]))
				name := string(bytes.TrimRight(buf[i+syscall.SizeofInotifyEvent:i+syscall.SizeofInotifyEvent+int(ev.Len)], "\x00"))
				i += syscall.SizeofInotifyEvent + int(ev.Len)
				if names[name] {
					out <- name
				}
			}
		}
	}()
	return out, nil
}
