// Command stewardkit shows a steward whose role card names kit files: the
// kit is read once and laid as the first of the system block, the same bytes
// every call; a steward with no kit gets the window it always got.
//
//	go run ./examples/stewardkit
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/CharlesMod/beekeeper/keeper"
)

func main() {
	dir, err := os.MkdirTemp("", "stewardkit-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	os.MkdirAll(filepath.Join(dir, "kit"), 0o755)
	os.WriteFile(filepath.Join(dir, "kit", "voice.txt"), []byte("You are the colony's steward, dry and brief.\nSpeak plainly.\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "kit", "brief.txt"), []byte("Keep the colonists fed before anything else.\n"), 0o644)

	it := keeper.Item{ID: "item-1", Tier: "objective", Says: "water the roses"}
	plain := &keeper.Steward{}
	first := plain.Window(it)[0].Content
	fmt.Printf("# a role with no kit: system block %d bytes, first line %q\n", len(first), line1(first))

	kit, err := keeper.LoadKit(dir, []string{"kit/voice.txt", "kit/brief.txt"})
	if err != nil {
		panic(err)
	}
	with := &keeper.Steward{Kit: kit}
	a, b := with.Window(it)[0].Content, with.Window(keeper.Item{ID: "item-2", Tier: "idle", Says: "tidy up"})[0].Content
	fmt.Printf("\n# a role with a two-file kit: system block %d bytes, first line %q\n", len(a), line1(a))
	fmt.Printf("  the kit is %d bytes; the old block follows it intact: %v\n", len(kit), strings.HasSuffix(a, first))
	fmt.Printf("  the same bytes for another item: %v\n", a == b)

	if _, err := keeper.LoadKit(dir, []string{"../outside.txt"}); err != nil {
		fmt.Println("\n# a kit path outside the folder is refused:", err)
	}

	// two items about two characters: the card of each is laid right after the kit
	cards := filepath.Join(dir, "cast")
	os.MkdirAll(cards, 0o755)
	os.WriteFile(filepath.Join(cards, "ana.json"), []byte(`{"name":"Ana","description":"A cook, quick to laugh.","personality":"warm, teasing"}`), 0o644)
	os.WriteFile(filepath.Join(cards, "bram.json"), []byte(`{"name":"Bram","description":"A gunner, slow to speak.","personality":"gruff, dry"}`), 0o644)
	cast := &keeper.Steward{Kit: kit, Cards: cards}
	wa := cast.Window(keeper.Item{ID: "ask-o1", Tier: "owed", Says: "Ana was spoken to", Subject: "Ana"})[0].Content
	wb := cast.Window(keeper.Item{ID: "ask-o2", Tier: "owed", Says: "Bram was spoken to", Subject: "Bram"})[0].Content
	wn := cast.Window(keeper.Item{ID: "item-3", Tier: "idle", Says: "tidy up"})[0].Content
	fmt.Println("\n# an item about a character gets that card's voice right after the kit")
	fmt.Printf("  Ana  card block: %q\n", line1(strings.TrimPrefix(wa, kit+"\n\n")))
	fmt.Printf("  Bram card block: %q\n", line1(strings.TrimPrefix(wb, kit+"\n\n")))
	fmt.Printf("  the kit's bytes are the first bytes of both: %v, and they differ after it: %v\n", strings.HasPrefix(wa, kit) && strings.HasPrefix(wb, kit), wa != wb)
	fmt.Printf("  an item about no one gets the window it always got: %v\n", wn == a)
}

func line1(s string) string { return strings.SplitN(s, "\n", 2)[0] }
