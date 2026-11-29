// stand-in-phone answers a chat hold at the fingerprint tier as the phone
// would, with the spine's stand-in key (a toy key, never a real one; what it
// lets run says "by the stand-in"). It is a client of beekeeper-http's
// owner route, for showing the route on a machine with no phone:
//
//	go run ./examples/stand-in-phone -key K -pub K.pub.json   # the key for beekeeper-http -keeper-key
//	go run ./examples/stand-in-phone -key K -hold hold-1      # GET /owner/holds/hold-1, sign, POST
//
// It is not an example the landing runs (its folder is not named example):
// it needs a door with a hold.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/CharlesMod/bees/anatomy/spine"
)

func main() {
	key := flag.String("key", "", "the stand-in's key file (made there if it is not)")
	pub := flag.String("pub", "", "write the stand-in's public key here, as a keeper_key, and stop")
	door := flag.String("door", "http://127.0.0.1:8088", "beekeeper-http's address")
	hold := flag.String("hold", "", "the hold to answer")
	flag.Parse()
	if err := run(*key, *pub, *door, *hold); err != nil {
		fmt.Fprintln(os.Stderr, "stand-in-phone:", err)
		os.Exit(1)
	}
}

func run(key, pub, door, hold string) error {
	phone, err := spine.StandInPhoneAt(key)
	if err != nil {
		return err
	}
	if pub != "" {
		b, _ := json.Marshal(phone.Key())
		return os.WriteFile(pub, b, 0o644)
	}
	res, err := http.Get(door + "/owner/holds/" + hold)
	if err != nil {
		return err
	}
	var h struct {
		Act       string `json:"act"`
		Declared  string `json:"declared"`
		Challenge string `json:"challenge"`
	}
	err = json.NewDecoder(res.Body).Decode(&h)
	res.Body.Close()
	if err != nil {
		return err
	}
	fmt.Printf("phone: %s is %s; challenge %s; declared %d bytes\n", hold, h.Act, h.Challenge, len(h.Declared))
	sig, err := phone.SignDeclared([]byte(h.Declared), h.Challenge)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"id": hold, "sig": sig, "by": "stand-in"})
	res, err = http.Post(door+"/owner/holds", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	fmt.Printf("phone: POST /owner/holds {id, sig, by} -> %s %s", res.Status, b)
	return nil
}
