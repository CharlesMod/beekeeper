// Command discord-face shows the Discord door wearing the Messenger's one
// face and name (the one-soul rule), against a stand-in Discord and a
// stand-in Hive (a page folder's avatar.json and a honey socket that serves
// the picture's bytes, as the frame's do): at start, her face is already
// the bot's (Discord's copy re-encoded) and nothing is set; her card is
// renamed and the bot's username follows; a second rename is refused as
// Discord refuses one made too often, and is said; her face changes in the
// Hive and the bot's avatar follows; a door with no Hive says so and
// leaves its avatar alone. Every change is an event (a file written), no
// timer. Run it and read it:
//
//	go run ./examples/discord-face
//
// It asserts nothing.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/CharlesMod/beekeeper/doors/discord"
	sd "github.com/CharlesMod/beekeeper/standin/discord"
)

func must(err error) {
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
}

const toyToken = "toy-token-for-the-stand-in-not-a-secret"

// picture is a plain face of one colour, with a mark in its corner.
func picture(c color.RGBA, asJPEG bool) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 96, 96))
	for y := 0; y < 96; y++ {
		for x := 0; x < 96; x++ {
			p := c
			if x < 32 && y < 32 {
				p = color.RGBA{255, 255, 255, 255}
			}
			img.Set(x, y, p)
		}
	}
	var b bytes.Buffer
	if asJPEG {
		must(jpeg.Encode(&b, img, &jpeg.Options{Quality: 85}))
	} else {
		must(png.Encode(&b, img))
	}
	return b.Bytes()
}

// hive is a stand-in frame home: honey.sock serves GET /get/NAME.
type hive struct {
	dir   string
	mu    sync.Mutex
	honey map[string][]byte
}

func (h *hive) put(b []byte) string {
	name := fmt.Sprintf("%x", sha256.Sum256(b))
	h.mu.Lock()
	h.honey[name] = b
	h.mu.Unlock()
	return name
}

// avatar keeps a face in honey and names it in avatar.json, as the
// frame's page does when the phone sets it.
func (h *hive) avatar(b []byte) string {
	name := h.put(b)
	j, _ := json.Marshal(map[string]string{"honey": name, "type": "image/png"})
	must(os.WriteFile(filepath.Join(h.dir, "page", "avatar.json"), j, 0o600))
	return name
}

func card(path, name string) {
	j, _ := json.Marshal(map[string]string{"name": name, "description": "the Messenger"})
	must(os.WriteFile(path, j, 0o600))
}

func main() {
	ctx := context.Background()
	dir, err := os.MkdirTemp("", "beekeeper-discord-face-")
	must(err)
	tokenFile := filepath.Join(dir, "token")
	must(os.WriteFile(tokenFile, []byte(toyToken), 0o600))

	h := &hive{dir: filepath.Join(dir, "frame"), honey: map[string][]byte{}}
	must(os.MkdirAll(filepath.Join(h.dir, "page"), 0o700))
	l, err := net.Listen("unix", filepath.Join(h.dir, "honey.sock"))
	must(err)
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		b, ok := h.honey[strings.TrimPrefix(r.URL.Path, "/get/")]
		h.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	cardPath := filepath.Join(dir, "queen", "persona.json")
	must(os.MkdirAll(filepath.Dir(cardPath), 0o700))
	card(cardPath, "Rocky")

	orange := color.RGBA{230, 120, 30, 255}
	s, err := sd.Start(toyToken)
	must(err)
	s.Username = "Rocky"
	s.Face = picture(orange, true) // what Discord holds today: the same face, re-encoded
	fmt.Println("=== a stand-in Discord; the bot is", s.Username, "wearing an orange face (Discord's JPEG of it)")
	name := h.avatar(picture(orange, false))
	fmt.Printf("=== the stand-in Hive keeps her face (orange, PNG) as honey %.12s, her card names her Rocky\n", name)

	bot, err := discord.Open(ctx, s.Gateway, s.API, tokenFile, func(discord.Message) {}, s.Roots)
	must(err)
	bot.CDN = s.CDN
	<-s.Ready
	d := &discord.Door{Bot: bot}
	watching, worn := make(chan struct{}), make(chan string)
	go d.Follow(ctx, discord.Look{Hive: h.dir, Card: cardPath, State: filepath.Join(dir, "state"), Watching: watching, Worn: worn})
	<-worn
	<-watching

	fmt.Println("\n=== her card is renamed Rocky Bee")
	card(cardPath, "Rocky Bee")
	fmt.Println("    stand-in Discord:", <-s.Changes)
	<-worn

	fmt.Println("\n=== renamed again, Rocky Three, while Discord refuses names changed too fast; then her face turns blue in the Hive")
	s.RefuseNames = true
	card(cardPath, "Rocky Three")
	<-worn
	name = h.avatar(picture(color.RGBA{30, 90, 220, 255}, false))
	fmt.Printf("    honey %.12s; stand-in Discord: %s\n", name, <-s.Changes)
	<-worn
	fmt.Println("    the bot is now", s.Username)

	fmt.Println("\n=== a door started with no Hive")
	(&discord.Door{Bot: bot}).Follow(ctx, discord.Look{State: filepath.Join(dir, "state2")})
	fmt.Println("records:", dir)
}
