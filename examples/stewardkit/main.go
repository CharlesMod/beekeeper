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
}

func line1(s string) string { return strings.SplitN(s, "\n", 2)[0] }
