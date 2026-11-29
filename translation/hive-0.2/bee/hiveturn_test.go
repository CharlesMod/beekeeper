package bee_test

// hiveturn_test.go — every line keeps its speaker (docs/spec/steps/B2.md):
// what a person said is the only thing in a user turn of hers; all the hive
// tells her is one system turn of its own, each line naming the bee or part
// that speaks, opened by what her last reply's acts came to.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/CharlesMod/hive/nursery/standin"
)

// A landing, a person's ask, a ring with nobody speaking and a person's
// thanks, each as her mind is sent it: the person's words alone in their
// turn, everything else in the hive's turn just before them (or alone at
// the end), her last reply's acts first in it, a landing's verdict and
// receipts before the clerk's own words, a ring named as the timers bee's;
// a hive line she says back at her head is still cut.
func TestTheHiveSpeaksInItsOwnTurnAndThePersonInTheirs(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "videos"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "videos", "film"), make([]byte, 5000), 0o600); err != nil {
		t.Fatal(err)
	}
	const rang = `[the timers bee: the timer "tea" rang just now]`
	clerkGo := make(chan struct{})
	k := newTalk(t, talkRig{house: true,
		replies: []standin.Reply{
			standin.Calls("hatch", map[string]any{"aloud": "I'll have a look.", "bee": "clerk", "asked": "what takes the space"}),
			sayIt("Most of it is your videos."),
			setTea, sayIt("Set."),
			sayIt(rang + "\nYour tea is ready."),
			sayIt("You're welcome."),
		},
		clerk: []standin.Reply{standin.Calls("disk", nil),
			standin.Calls("end", map[string]any{"why": "the videos folder", "from": []any{1}})},
		clerkGo: clerkGo, clerkRoot: root,
	})
	live := k.follow(t, "")
	said := []string{"what's taking up the space?", "set a tea timer", "thanks"}
	k.say(t, said[0])
	live.wake()
	close(clerkGo) // its landing wakes her with nobody speaking
	live.wake()
	k.say(t, said[1])
	live.wake()
	k.ringNow(t, "tea")
	if got := strings.Join(live.wake(), "\n"); !strings.Contains(got, "words: Your tea is ready.") || strings.Contains(got, "timers bee") {
		t.Errorf("RED: the ring line she said back at her head was not cut:\n%s", got)
	}
	k.say(t, said[2])
	live.wake()

	resp, err := standin.Get(k.engine.URL, "/standin")
	if err != nil {
		t.Fatal(err)
	}
	var s struct{ Sent []standin.Sent }
	json.NewDecoder(resp.Body).Decode(&s)
	resp.Body.Close()
	role := func(m map[string]any) string { r, _ := m["role"].(string); return r }
	last := s.Sent[len(s.Sent)-1].Messages
	for i, m := range last {
		if role(m) == "user" && !slices.Contains(said, content(m)) {
			t.Errorf("RED: user turn %d holds more than a person's words:\n%s", i, content(m))
		}
	}
	// the turn each wake laid last, by what woke it
	ends := func(woke string) (hive, user string) {
		for _, sent := range s.Sent {
			msgs := sent.Messages
			n := len(msgs)
			switch {
			case role(msgs[n-1]) == "user" && content(msgs[n-1]) == woke && n > 1 && role(msgs[n-2]) == "system":
				return content(msgs[n-2]), woke
			case woke == "" && role(msgs[n-1]) == "system" && n > 1:
				hive = content(msgs[n-1])
			}
		}
		return hive, ""
	}
	if hive, _ := ends(said[2]); !strings.HasPrefix(hive, "[hive: your last reply ran no act]\n") {
		t.Errorf("RED: the person's thanks was not laid after a hive turn opened by her last reply's record:\n%s", hive)
	}
	// the landing came while her hatch's result was still to come back: it
	// is the same reply, whose act was the hatch
	if hive, user := ends(said[1]); user == "" || !strings.HasPrefix(hive+"\n", "[hive: your last reply's acts: hatch done]\n") {
		t.Errorf("RED: the person's ask after a landing:\n%s", hive)
	}
	var landing, ring string
	for _, sent := range s.Sent {
		msgs := sent.Messages
		if m := msgs[len(msgs)-1]; role(m) == "system" && len(msgs) > 1 {
			if strings.Contains(content(m), "[the task clerk.") && landing == "" {
				landing = content(m)
			}
			if strings.Contains(content(m), rang) {
				ring = content(m)
			}
		}
	}
	verdict, words := strings.Index(landing, `{"verdict":"backed"`), strings.Index(landing, `the clerk bee's own words: "the videos folder"`)
	if !strings.HasPrefix(landing, "[hive: your last reply's acts: hatch done]\n") || verdict < 0 || words < verdict ||
		!strings.Contains(landing, `"act":"disk","outcome":"ran"`) {
		t.Errorf("RED: the landing was not laid alone at the end as a hive turn, its facts before the clerk's words:\n%s", landing)
	}
	if !strings.HasPrefix(ring, "[hive: your last reply's acts: timer_set done]\n") {
		t.Errorf("RED: the ring was not laid alone at the end as a hive turn naming the timers bee, her acts' record first:\n%s", ring)
	}
	for _, l := range strings.Split(landing+"\n"+ring, "\n") {
		if !strings.HasPrefix(l, "[") || !strings.HasSuffix(l, "]") {
			t.Errorf("a line of the hive's turn is not one bracketed line: %q", l)
		}
	}
}

// A reply whose act is a standard one (again: a moment set) ran an act:
// her acts' record before the person's next words says so, never that it
// ran none.
func TestTheRecordCountsAMomentSet(t *testing.T) {
	k := newTalk(t, talkRig{replies: []standin.Reply{
		{Words: "I'll look again in ten minutes.", Calls: []standin.Call{{Name: "again", Args: map[string]any{"in_s": 600}}}},
		sayIt("Yes."),
	}})
	live := k.follow(t, "")
	k.say(t, "check back in ten minutes")
	live.wake()
	k.say(t, "did you set it?")
	live.wake()
	msgs := k.lastSent(t).Messages
	if hive := content(msgs[len(msgs)-2]); !strings.HasPrefix(hive, "[hive: your last reply's acts: again done]") {
		t.Errorf("RED: her last reply set a moment, and the record says:\n%s", hive)
	}
}

// A person's words always begin a new reply, even when her last act's
// result comes back with them (a moment set, a hatch said aloud): the
// record before their next words is of what that reply did, not of the
// act before it.
func TestAPersonsWordsBeginANewReply(t *testing.T) {
	hatch := standin.Calls("hatch", map[string]any{"aloud": "I'll have a look.", "bee": "clerk", "asked": "what takes the space"})
	for _, c := range []struct {
		name  string
		first standin.Reply
		rig   func(*talkRig)
	}{
		{"a moment set", standin.Reply{Words: "I'll look again in ten minutes.", Calls: []standin.Call{{Name: "again", Args: map[string]any{"in_s": 600}}}}, nil},
		{"a hatch said aloud, before its landing", hatch, func(r *talkRig) {
			r.clerk, r.clerkGo, r.clerkRoot = []standin.Reply{standin.Calls("end", map[string]any{"why": "x"})}, make(chan struct{}), t.TempDir()
		}},
	} {
		rig := talkRig{replies: []standin.Reply{c.first, sayIt("Yes."), sayIt("Fine.")}}
		if c.rig != nil {
			c.rig(&rig)
		}
		k := newTalk(t, rig)
		live := k.follow(t, "")
		for _, w := range []string{"check on it", "did you?", "good"} {
			k.say(t, w)
			live.wake()
		}
		msgs := k.lastSent(t).Messages
		if hive := content(msgs[len(msgs)-2]); !strings.HasPrefix(hive, "[hive: your last reply ran no act]") {
			t.Errorf("RED: %s: her last reply ran no act, and the record says:\n%s", c.name, hive)
		}
		if rig.clerkGo != nil {
			close(rig.clerkGo) // the clerk may land now, so her Nurse can end
		}
	}
}
