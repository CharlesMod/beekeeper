package keeper

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// cardLaid is one character's voice as last read: the file's bytes it came
// from (a changed file is read again) and the voice laid for them.
type cardLaid struct {
	raw   []byte
	voice string
}

// cardCache is a steward's characters, read by name from its Cards folder.
type cardCache struct {
	mu   sync.Mutex
	laid map[string]cardLaid
}

var notFileName = regexp.MustCompile(`[^a-z0-9]+`)

// castFile is the file name a body gives a character's card: the name in
// lower case, runs of anything else as one "_".
func castFile(name string) string {
	s := strings.Trim(notFileName.ReplaceAllString(strings.ToLower(name), "_"), "_")
	if s == "" {
		return "colonist.json"
	}
	return s + ".json"
}

// voiceOf is the voice of the character an item is about, or "" when the
// item names none or the Cards folder holds no card for it. The file is read
// again only when its bytes changed since the last time.
func (s *Steward) voiceOf(it Item) string {
	if s.Cards == "" || it.Subject == "" {
		return ""
	}
	path := filepath.Join(s.Cards, castFile(it.Subject))
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	s.cards.mu.Lock()
	defer s.cards.mu.Unlock()
	if old, ok := s.cards.laid[it.Subject]; ok && bytes.Equal(old.raw, raw) {
		return old.voice
	}
	card, err := LoadCard(path, "")
	if err != nil {
		return ""
	}
	meter, budget := &Meter{}, 0
	if s.Mind != nil && s.Mind.Engine != nil {
		meter = &s.Mind.Meter
		budget = int(s.Settings.CardShare * float64(s.Mind.Engine.Share().Context))
	}
	voice, _ := card.Voice(meter, budget)
	if s.cards.laid == nil {
		s.cards.laid = map[string]cardLaid{}
	}
	s.cards.laid[it.Subject] = cardLaid{raw: raw, voice: voice}
	return voice
}
