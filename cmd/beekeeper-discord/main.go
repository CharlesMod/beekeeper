// beekeeper-discord is a door to beeKeeper through a Discord bot. A message
// from the keeper's own account (-owner, her user id) is the owner's word
// through the door "discord:keeper"; anyone else's is another person's,
// through "discord". Her replies go back to the channel. A held act is
// posted with why and where its words came from (and the gate's
// declaration when there is one); the keeper answers "yes hold-1" from her
// own account. A hold at the fingerprint tier is never answered by a typed
// word.
//
// The bot's token is the keeper's secret: give the path of an owner-only
// file (-token-file, mode 600). The door reads it and never prints it.
//
//	beekeeper-discord -token-file ~/.config/beekeeper/discord-token -owner 1234567890 -reach ~/notes
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"

	"github.com/CharlesMod/beekeeper/doors/discord"
	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
	"github.com/CharlesMod/beekeeper/wire"
)

func main() {
	var (
		tokenFile = flag.String("token-file", "", "an owner-only file holding the bot's token (never printed)")
		owner     = flag.String("owner", "", "the keeper's own Discord user id: her messages are the owner's word")
		gateway   = flag.String("gateway", "wss://gateway.discord.gg/?v=10&encoding=json", "the gateway")
		api       = flag.String("api", "https://discord.com/api/v10", "the REST route")
		url       = flag.String("engine", "http://127.0.0.1:47480", "easyEngine base URL")
		etoken    = flag.String("engine-token", os.Getenv("EASY_ENGINE_TOKEN"), "easyEngine token")
		useStd    = flag.Bool("standin", false, "use the stand-in engine (echoes; no model)")
		dir       = flag.String("dir", "", "base dir (default ~/.local/share/beekeeper/discord)")
		reach     = flag.String("reach", "", "folders the hands may reach, comma separated (none: no hands)")
		cardPath  = flag.String("card", "", "a character card (JSON or PNG) for her voice")
		memory    = flag.Bool("memory", true, "use memory")
		hive      = flag.String("hive", "", "the frame's home (its page/avatar.json and honey.sock): the bot wears her avatar from honey, and her card's name (-card) as its username, following each change")
		dm        = flag.Bool("dm", false, "direct messages only (a bot in no server): she opens a DM with the keeper, says hello first once, and hears no server")
	)
	flag.Parse()
	if err := run(*tokenFile, *owner, *gateway, *api, *url, *etoken, *useStd, *dir, *reach, *cardPath, *memory, *dm, *hive); err != nil {
		fmt.Fprintln(os.Stderr, "beekeeper-discord:", err)
		os.Exit(1)
	}
}

func run(tokenFile, owner, gateway, api, url, etoken string, useStd bool, dir, reach, cardPath string, withMemory, dm bool, hive string) error {
	if tokenFile == "" || owner == "" {
		return fmt.Errorf("give -token-file and -owner")
	}
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "share", "beekeeper", "discord")
	}
	ctx := context.Background()
	var eng engine.Engine = engine.NewEasy(url, etoken)
	if useStd {
		eng = standin.New(8192)
	}
	if _, err := eng.Attach(ctx, engine.Profile{Name: "beekeeper-discord", Slots: 1, MinSlots: 1, CtxMax: 32768, CtxFloor: 8192}); err != nil {
		if _, away := err.(*engine.Away); !away {
			return fmt.Errorf("attach: %w", err)
		}
	}
	d := &discord.Door{Mind: &keeper.Mind{Engine: eng, OnCall: func(r keeper.CallReport) { fmt.Fprintln(os.Stderr, r.String()) }},
		Settings: keeper.Defaults(), Dir: dir, Owner: owner}
	d.Mind.Again = d.Reforming
	if cardPath != "" {
		c, err := keeper.LoadCard(cardPath, "")
		if err != nil {
			return err
		}
		d.Card = c
	}
	if err := Hands(d, dir, folders(reach)); err != nil {
		return err
	}
	if withMemory {
		m, err := mb.Open(filepath.Join(dir, "memory"), mb.Options{})
		if err != nil {
			return err
		}
		defer m.Close()
		d.Memory = wire.Memory{Mem: m}
	}
	if dm {
		discord.Intents, d.DMOnly = discord.DMIntents, true
	}
	bot, err := discord.Open(ctx, gateway, api, tokenFile, func(m discord.Message) { d.Heard(ctx, m) })
	if err != nil {
		return err
	}
	d.Bot = bot
	fmt.Fprintln(os.Stderr, "[discord] listening; the owner is", owner)
	// Her one face and name (the one-soul rule): the bot follows the Hive's
	// avatar and her card's name, now and on each change.
	go d.Follow(ctx, discord.Look{Hive: hive, Card: cardPath, State: dir})
	if dm {
		if err := d.Hello(ctx, "The keeper's direct messages with you are open: you message them as a friend would, and you have just come online. Say hello first, in one short line, in your own voice."); err != nil {
			fmt.Fprintln(os.Stderr, "[discord] hello:", err)
		}
	}
	// The gateway's connection ending is the event this door exits on (with
	// an error, so a service that keeps it running starts it again).
	<-bot.Done
	return fmt.Errorf("the gateway closed the connection")
}

// Hands gives the door the four system hands through a spine at
// strictness held, reaching only reach.
func Hands(d *discord.Door, dir string, reach []string) error {
	if len(reach) == 0 {
		return nil
	}
	card, err := wire.Card("chat", "held", reach)
	if err != nil {
		return err
	}
	discord.OwnDoor(card)
	sp := spine.New(card, nil, nil)
	if err := discord.PlugInto(sp); err != nil {
		return err
	}
	if err := wire.PlugHands(sp, filepath.Join(dir, "keep"), reach[0]); err != nil {
		return err
	}
	d.Spine, d.Gate, d.Acts = sp, wire.Gate{Spine: sp}, keeper.OnlyVerbs(wire.SystemActs(), cardVerbs(card))
	return nil
}

func folders(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			if abs, err := filepath.Abs(f); err == nil {
				out = append(out, abs)
			}
		}
	}
	return out
}

// cardVerbs are the verbs her card names.
func cardVerbs(c *spine.Card) []string {
	var v []string
	for _, a := range c.Acts {
		v = append(v, a.Verb)
	}
	return v
}
