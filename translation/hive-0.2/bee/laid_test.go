package bee_test

// laid_test.go — the laid turns are what was sent to her mind, not a
// rebuilding of it: the same turns, in the same order, and the same tools.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CharlesMod/hive/bee"
	"github.com/CharlesMod/hive/nursery/standin"
)

func TestTheLaidTurnsAreWhatHerMindWasSent(t *testing.T) {
	k := newTalk(t, talkRig{replies: []standin.Reply{setTea, sayIt("Your tea timer is set.")}})
	door := httptest.NewServer(http.HandlerFunc(k.flights.ServeLaid))
	defer door.Close()
	laid := func() (bee.Laid, int) {
		resp, err := http.Get(door.URL + "?flight=" + bee.Messenger + "." + bee.Thread)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var l bee.Laid
		json.NewDecoder(resp.Body).Decode(&l)
		return l, resp.StatusCode
	}
	if _, status := laid(); status != http.StatusConflict {
		t.Errorf("before her first call the laid turns answered %d, want 409", status)
	}
	live := k.follow(t, "")
	k.say(t, "set a tea timer")
	live.wake()

	resp, err := standin.Get(k.engine.URL, "/standin")
	if err != nil {
		t.Fatal(err)
	}
	var s struct{ Sent []standin.Sent }
	json.NewDecoder(resp.Body).Decode(&s)
	resp.Body.Close()
	sent := s.Sent[len(s.Sent)-1]
	got, _ := laid()
	if len(got.Turns) != len(sent.Messages) {
		t.Fatalf("laid %d turns, her mind was sent %d", len(got.Turns), len(sent.Messages))
	}
	for i, m := range sent.Messages {
		if got.Turns[i].Role != m["role"] || got.Turns[i].Content != content(m) {
			t.Errorf("turn %d laid as %s %q, sent as %v %q", i, got.Turns[i].Role, got.Turns[i].Content, m["role"], content(m))
		}
	}
	var tools []string
	for _, tl := range sent.Tools {
		f, _ := tl["function"].(map[string]any)
		name, _ := f["name"].(string)
		tools = append(tools, name)
	}
	if strings.Join(got.Tools, ",") != strings.Join(tools, ",") {
		t.Errorf("laid tools %v, sent %v", got.Tools, tools)
	}
	if l := got.Layers; l.Hive == 0 || l.Kit == 0 || l.Persona == 0 || l.Memory == 0 || l.Now == 0 {
		t.Errorf("a layer is empty: %+v", l)
	}

	// a call that found no answer was not sent whole: the laid turns stay
	// the last call her mind answered
	k.engine.Close()
	k.say(t, "and another")
	live.wake()
	if after, _ := laid(); len(after.Turns) != len(got.Turns) {
		t.Errorf("a call her mind never answered is laid: %d turns, the last answered had %d", len(after.Turns), len(got.Turns))
	}
}

// Her item is sealed: while the house is locked her laid turns are refused,
// since what was opened under it must not stay readable; open, they show.
func TestHerLaidTurnsAreShutWhileTheHouseIsLocked(t *testing.T) {
	k := newTalk(t, talkRig{house: true, replies: []standin.Reply{sayIt("Hello.")}})
	if err := k.house.Unlock("phone", keeperSecret()); err != nil {
		t.Fatal(err)
	}
	live := k.follow(t, "")
	k.say(t, "hello")
	live.wake()
	door := httptest.NewServer(http.HandlerFunc(k.flights.ServeLaid))
	defer door.Close()
	status := func() int {
		resp, err := http.Get(door.URL + "?flight=" + bee.Messenger + "." + bee.Thread)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if s := status(); s != http.StatusOK {
		t.Errorf("open, her laid turns answered %d", s)
	}
	k.house.Lock()
	if s := status(); s != http.StatusLocked {
		t.Errorf("locked, her laid turns answered %d, want 423", s)
	}
}
