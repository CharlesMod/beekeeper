package bee_test

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CharlesMod/hive/bee"
	"github.com/CharlesMod/hive/nursery/standin"
)

// town is a made-up town: the keeper's own place never enters a test.
const town = "Thornbury Vale"

// weatherService is a stand-in for the free weather service: it finds the
// made-up town alone, and gives one forecast.
func weatherService(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") != town {
			w.Write([]byte(`{}`))
			return
		}
		w.Write([]byte(`{"results":[{"name":"` + town + `","admin1":"Nowhere Shire","country":"Made-up Land","latitude":51.5,"longitude":-2.5}]}`))
	})
	mux.HandleFunc("GET /forecast", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"current":{"temperature_2m":11.5,"weather_code":3,"precipitation":0},
			"daily":{"temperature_2m_max":[14.2],"temperature_2m_min":[7.9],"precipitation_sum":[2.4],"precipitation_probability_max":[80]}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// She asks for a setting the house lacks, once: the weather is refused
// naming house.place; the keeper's own answer on her thread is kept, in
// the home's settings and owner-only, a later pass of the same turn
// included; then the weather is read, and asked again it is read with no
// asking. Never kept: a place named in words she read (a landing, a page),
// in another person's words, or a part of one of the keeper's words
// ("Bath" in "bathroom"); and the keeper's words go when the wake rests.
// Undo puts the setting back blank. The town is never on the hum.
func TestSheAsksForASettingOnceAndKeepsTheKeepersAnswer(t *testing.T) {
	setting := func(value string) standin.Reply {
		return standin.Calls("setting", map[string]any{"name": "house.place", "value": value})
	}
	weather := standin.Calls("weather", nil)
	k := newTalk(t, talkRig{weather: weatherService(t).URL, keeper: true, replies: []standin.Reply{
		weather, sayIt("Which town is the house in?"),
		weather, setting(town), sayIt("I will remember it."),
		setting("Fakeham"), sayIt("I will not keep that."),
		setting("Fakeham"), sayIt("Only the keeper sets that."),
		setting("Bath"), sayIt("Not kept."),
		setting("Nice"), sayIt("Not kept."),
		weather, sayIt("It is 11.5 degrees."),
	}})
	live := k.follow(t, "")

	k.say(t, "what's the weather?")
	want := "1 heard: what's the weather?\n1 receipt: weather refused\n1 end: done\n2 words: Which town is the house in?\n2 end: done\nrest"
	if got := strings.Join(live.wake(), "\n"); got != want {
		t.Fatalf("with no place kept she read:\n%s\nwant:\n%s", got, want)
	}

	// her first call of this turn is the weather again, refused; the
	// keeper's words are still theirs in the pass after it
	k.say(t, "it's "+town)
	want = "3 heard: it's " + town + "\n3 receipt: weather refused\n3 end: done\n4 receipt: setting ran\n4 end: done\n5 words: I will remember it.\n5 end: done\nrest"
	if got := strings.Join(live.wake(), "\n"); got != want {
		t.Fatalf("the keeper's answer read:\n%s\nwant:\n%s", got, want)
	}
	if said := k.flights.Keepers(k.fl.ID); said != "" {
		t.Errorf("the keeper's words outlived the wake that took them: %q", said)
	}
	// kept sealed under the house, never plain in the home
	kept := func() string {
		t.Helper()
		v, err := k.answers.Get("house.place")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := kept(); v != town {
		t.Fatalf("the keeper's answer is not kept: %q", v)
	}
	path := filepath.Join(k.home, "asked.json.sealed")
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the keeper's answers are not the owner's alone: %v", err)
	}
	filepath.WalkDir(k.home, func(p string, d fs.DirEntry, err error) error {
		if raw, _ := os.ReadFile(p); err == nil && !d.IsDir() && strings.Contains(string(raw), town) {
			t.Errorf("the keeper's answer lies plain in %s", p)
		}
		return nil
	})

	refused := func(why string) {
		t.Helper()
		if got := strings.Join(live.wake(), "\n"); !strings.Contains(got, "receipt: setting refused") {
			t.Fatalf("%s was kept:\n%s", why, got)
		}
		if v := kept(); v != town {
			t.Fatalf("%s changed the settings: %q", why, v)
		}
	}
	// words she read are never the keeper's: a landing naming a place
	if err := k.flights.Word(k.fl.ID, "the clerk read in a note: the house is in Fakeham"); err != nil {
		t.Fatal(err)
	}
	refused("a place in words she read")
	k.sayAs(t, "it's Fakeham")
	refused("a place in another person's words")
	k.say(t, "the bathroom is cold")
	refused("a part of one of the keeper's words")
	k.say(t, "it's nicer upstairs")
	refused("a part of one of the keeper's words")

	k.say(t, "what's the weather?")
	if got := strings.Join(live.wake(), "\n"); !strings.Contains(got, "receipt: weather ran") || strings.Contains(got, "refused") {
		t.Fatalf("with the place kept she read:\n%s", got)
	}

	if r := k.hands.Run(context.Background(), bee.Call{Flight: k.fl.ID, Hand: "undo", Why: "a test"}); r.Outcome() != bee.Ran {
		t.Fatalf("undo of the setting: %+v %+v", r, r.Refused)
	}
	if v := kept(); v != "" {
		t.Errorf("undo did not put the setting back: %q", v)
	}
	all, _, _ := k.hum.Since(0, "")
	for _, e := range all {
		if strings.Contains(string(e.Body), "Thornbury") {
			t.Errorf("the place is on the hum in %s: %s", e.Name, e.Body)
		}
	}
}
