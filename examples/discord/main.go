// Command discord shows the Discord door against a stand-in of Discord's
// gateway and REST route on loopback, and the stand-in engine: the
// keeper's account and a stranger's in one channel, a held act shown to
// the channel, a stranger's "yes" not taken, the keeper's taken, and a
// hold at the fingerprint tier that no typed word answers. The bot's token
// is a toy one, in an owner-only file the door is given. Run it and read
// it:
//
//	go run ./examples/discord
//
// It asserts nothing.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/CharlesMod/bees/anatomy/spine"

	"github.com/CharlesMod/beekeeper/doors/discord"
	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	sd "github.com/CharlesMod/beekeeper/standin/discord"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
	"github.com/CharlesMod/beekeeper/wire"
)

func must(err error) {
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
}

const (
	keeperID = "100000000000000001"
	stranger = "200000000000000002"
	channel  = "300000000000000003"
	toyToken = "toy-token-for-the-stand-in-not-a-secret"
)

func main() {
	ctx := context.Background()
	dir, err := os.MkdirTemp("", "beekeeper-discord-")
	must(err)
	reach := filepath.Join(dir, "notes")
	must(os.MkdirAll(reach, 0o755))
	tokenFile := filepath.Join(dir, "token")
	must(os.WriteFile(tokenFile, []byte(toyToken), 0o600)) // owner-only, as the keeper's would be

	discordStandin, err := sd.Start(toyToken)
	must(err)
	fmt.Println("=== a stand-in Discord on loopback:", discordStandin.Gateway, discordStandin.API)

	eng := standin.New(8192)
	_, err = eng.Attach(ctx, engine.Profile{Name: "discord", Slots: 1, MinSlots: 1, CtxMax: 8192, CtxFloor: 2048})
	must(err)
	d := &discord.Door{Mind: &keeper.Mind{Engine: eng}, Settings: keeper.Defaults(), Dir: dir, Owner: keeperID}
	card, err := wire.Card("chat", "held", []string{reach})
	must(err)
	discord.OwnDoor(card)
	sp := spine.New(card, nil, nil)
	must(discord.PlugInto(sp))
	must(wire.PlugHands(sp, filepath.Join(dir, "keep"), reach))
	d.Spine, d.Acts = sp, wire.SystemActs()
	d.Gate = fingerprinted{wire.Gate{Spine: sp}}

	bot, err := discord.Open(ctx, discordStandin.Gateway, discordStandin.API, tokenFile, func(m discord.Message) { d.Heard(ctx, m) }, discordStandin.Roots)
	must(err)
	d.Bot = bot
	<-discordStandin.Ready

	step := func(who, name, words string, posts int) {
		fmt.Printf("\n--- %s says in the channel: %s\n", name, words)
		discordStandin.Tell(channel, who, name, words)
		for _, p := range discordStandin.Wait(ctx, posts) {
			fmt.Printf("bot posts to %s:\n    %s\n", p.Channel, strings.ReplaceAll(p.Content, "\n", "\n    "))
		}
	}
	step(keeperID, "keeper", "hello, how's it going?", 1)
	run := fmt.Sprintf(`act: run {"words": ["echo", "hello from the channel"], "folder": %q}`, reach)
	step(stranger, "sam", run, 2)
	step(stranger, "sam", "yes hold-1", 1)
	step(keeperID, "keeper", "yes hold-1", 1)
	keys := fmt.Sprintf(`act: write {"path": %q, "text": "a new key"}`, filepath.Join(reach, "keys.txt"))
	step(keeperID, "keeper", keys, 2)
	step(keeperID, "keeper", "yes fp-1", 1)
	fmt.Println("\nrecords:", dir)
}

// fingerprinted stands in for the spine's security declaration, which has
// not landed: a write to a file named for keys is held at the fingerprint
// tier, with a declaration filled here by hand. Everything else goes
// through the real gate.
type fingerprinted struct{ g wire.Gate }

func (f fingerprinted) Act(ctx context.Context, c keeper.Call) keeper.Receipt {
	p, _ := c.Args["path"].(string)
	if c.Act != "write" || !strings.Contains(p, "keys") {
		return f.g.Act(ctx, c)
	}
	d := &keeper.Declaration{}
	d.Call.Bee, d.Call.Role, d.Call.Act, d.Call.Args, d.Call.Why = "chat", "conversation", c.Act, c.Args, c.Why
	d.Sources, d.Touches, d.Undoable, d.Undo = c.Sources, []string{p}, true, "the keep has what was there"
	d.Asked.Door, d.Asked.By, d.Asked.Owner, d.Asked.Words = c.Asked, "keeper", true, c.AskedFor
	d.Touch = []string{"keys, identity and the Hive's own settings"}
	d.Warden.Rules, d.Warden.RulesWhy = "allow", "a write in reach (stand-in)"
	d.Needs.Tier, d.Needs.Rule = keeper.TierFingerprint, "high touch: keys"
	d.Digest = "toy-digest-0f3a9c2e7b1d4a58" // the spine's digest goes here
	return keeper.Receipt{Call: c, Outcome: "held", HeldAs: "fp-1", HeldWhy: "high touch: keys (a stand-in declaration)", Declaration: d}
}
