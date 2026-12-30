package keeper

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/CharlesMod/beekeeper/engine"
)

// Card is a character card in the common form (SillyTavern's v1, and
// chara_card_v2 and _v3): who a character is, for how she sounds. A card
// shapes the voice only. What a bee chooses is weighed in code, and her
// laws are in no card, so nothing here is laid as an instruction to choose
// by. A card is someone's text: it names no tool, setting or secret.
type Card struct {
	Spec        string // "chara_card_v3", "chara_card_v2", or "v1"
	Name        string
	Description string
	Personality string
	Scenario    string
	FirstMes    string
	MesExample  string
	// SystemPrompt and PostHistory are the card's own words for the top of
	// the window and for after the history.
	SystemPrompt string
	PostHistory  string
	Greetings    []string // alternate greetings
	// Extensions are the card's extras, raw, by name ("hive", "depth_prompt").
	Extensions map[string]json.RawMessage
	// Anchor and Registers are the hive's extras (extensions.hive), when the
	// card has them: a short line on how she sounds, and the registers to
	// pick from by what was said.
	Anchor    string
	Registers []Register
}

// Register is one way of sounding, picked in code by what was said: its
// exemplar is laid with the person's turn, with its length band.
type Register struct {
	Name     string `json:"name"`
	Exemplar string `json:"exemplar"`
	Words    int    `json:"words"` // the most words an answer in it runs to
	Cue      struct {
		Contains   []string `json:"contains"`
		StartsWith []string `json:"starts_with"`
		Default    bool     `json:"default"`
	} `json:"cue"`
}

// LoadCard reads a character card from a file: JSON, or a PNG with the
// card in a text chunk (ReadCard). user is who the card's {{user}} is: the speaker's name when
// it is known, else "the keeper".
func LoadCard(path, user string) (*Card, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := ReadCard(b, user)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// ReadCard reads a card from its bytes: a PNG card (the card's JSON in a
// text chunk, base64, keyword "ccv3" taken before "chara"), or the JSON
// itself: v2 and v3 (fields under "data", spec
// chara_card_v2 or _v3) or v1 (the fields at the top). Its macros are
// filled: {{char}} and <BOT> with its name, {{user}} and <USER> with user
// ("the keeper" if empty), {{original}} with nothing; others are left as
// written. The card's words are not otherwise changed.
func ReadCard(b []byte, user string) (*Card, error) {
	if bytes.HasPrefix(b, pngSignature) {
		j, err := pngCard(b)
		if err != nil {
			return nil, err
		}
		b = j
	}
	var top struct {
		Spec string          `json:"spec"`
		Data json.RawMessage `json:"data"`
		Name string          `json:"name"`
	}
	if err := json.Unmarshal(b, &top); err != nil {
		return nil, fmt.Errorf("not a card: %w", err)
	}
	body, spec := b, "v1"
	switch {
	case len(top.Data) > 0 && (top.Spec == "chara_card_v2" || top.Spec == "chara_card_v3" || top.Spec == ""):
		body, spec = top.Data, top.Spec
		if spec == "" {
			spec = "chara_card_v2"
		}
	case len(top.Data) > 0:
		return nil, fmt.Errorf("a card of spec %q is not read", top.Spec)
	case top.Name == "":
		return nil, fmt.Errorf("not a card: no name, and no data")
	}
	var d struct {
		Name         string                     `json:"name"`
		Description  string                     `json:"description"`
		Personality  string                     `json:"personality"`
		Scenario     string                     `json:"scenario"`
		FirstMes     string                     `json:"first_mes"`
		MesExample   string                     `json:"mes_example"`
		SystemPrompt string                     `json:"system_prompt"`
		PostHistory  string                     `json:"post_history_instructions"`
		Greetings    []string                   `json:"alternate_greetings"`
		Extensions   map[string]json.RawMessage `json:"extensions"`
	}
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, fmt.Errorf("not a card: %w", err)
	}
	if strings.TrimSpace(d.Name) == "" {
		return nil, fmt.Errorf("the card has no name")
	}
	if user == "" {
		user = "the keeper"
	}
	fill := macros(d.Name, user)
	c := &Card{Spec: spec, Name: d.Name, Description: fill(d.Description), Personality: fill(d.Personality),
		Scenario: fill(d.Scenario), FirstMes: fill(d.FirstMes), MesExample: fill(d.MesExample),
		SystemPrompt: fill(d.SystemPrompt), PostHistory: fill(d.PostHistory), Extensions: d.Extensions}
	for _, g := range d.Greetings {
		c.Greetings = append(c.Greetings, fill(g))
	}
	if raw, ok := d.Extensions["hive"]; ok {
		var h struct {
			Anchor    string `json:"anchor"`
			Registers struct {
				Registers []Register `json:"registers"`
			} `json:"registers"`
		}
		if json.Unmarshal(raw, &h) == nil {
			c.Anchor = fill(h.Anchor)
			for _, r := range h.Registers.Registers {
				// the hive's registers write the name as {name}
				r.Exemplar = strings.ReplaceAll(fill(r.Exemplar), "{name}", d.Name)
				c.Registers = append(c.Registers, r)
			}
		}
	}
	return c, nil
}

func macros(char, user string) func(string) string {
	re := regexp.MustCompile(`(?i)\{\{char\}\}|<bot>|\{\{user\}\}|<user>|\{\{original\}\}`)
	return func(s string) string {
		return re.ReplaceAllStringFunc(s, func(m string) string {
			switch strings.ToLower(m) {
			case "{{char}}", "<bot>":
				return char
			case "{{user}}", "<user>":
				return user
			}
			return ""
		})
	}
}

// Register picks the register that fits what was said, by the cues in
// the order the card lists them; the default one if none fits; nil if the
// card has none.
func (c *Card) Register(words string) *Register {
	w := strings.ToLower(strings.TrimSpace(words))
	var def *Register
	for i := range c.Registers {
		r := &c.Registers[i]
		for _, s := range r.Cue.Contains {
			if strings.Contains(w, strings.ToLower(s)) {
				return r
			}
		}
		for _, s := range r.Cue.StartsWith {
			s = strings.ToLower(s)
			if w == s || strings.HasPrefix(w, s) && !isLetter(w[len(s)]) {
				return r
			}
		}
		if r.Cue.Default && def == nil {
			def = r
		}
	}
	return def
}

func isLetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' }

// examples splits the card's examples into a header (the lines before the
// first exchange, such as the card's own word that they are not memories)
// and exchanges: by <START> when the card uses it, else at each line a
// speaker other than the character opens after the character has spoken.
func (c *Card) examples() (string, []string) {
	text := strings.TrimSpace(c.MesExample)
	if text == "" {
		return "", nil
	}
	if strings.Contains(strings.ToUpper(text), "<START>") {
		var out []string
		for _, p := range regexp.MustCompile(`(?i)<start>`).Split(text, -1) {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return "", out
	}
	// The one who speaks to the character is the first speaker who is not
	// her; an exchange opens at each line of theirs after she has spoken.
	speaker := regexp.MustCompile(`^([^:\n]{1,32}):`)
	who := func(line string) string {
		if m := speaker.FindStringSubmatch(line); m != nil {
			return strings.TrimSpace(m[1])
		}
		return ""
	}
	other := ""
	var head, out, cur []string
	charSpoke := false
	for _, line := range strings.Split(text, "\n") {
		w := who(line)
		if other == "" && w != "" && !strings.EqualFold(w, c.Name) {
			other = w
		}
		if w != "" && w == other && (charSpoke || cur == nil) {
			if cur != nil {
				out = append(out, strings.TrimSpace(strings.Join(cur, "\n")))
			}
			cur, charSpoke = []string{line}, false
			continue
		}
		if strings.EqualFold(w, c.Name) {
			charSpoke = true
		}
		if cur == nil {
			head = append(head, line)
		} else {
			cur = append(cur, line)
		}
	}
	if cur != nil {
		out = append(out, strings.TrimSpace(strings.Join(cur, "\n")))
	}
	return strings.TrimSpace(strings.Join(head, "\n")), out
}

// Voice is the card as laid in the top band, within budget tokens (0 is
// no bound), and what was cut to fit. It is laid once, in the stable
// prefix, so it is cached and an idle call does not evict it. The examples
// are laid as examples of manner, never as past turns she could take for
// memory. When the window is tight, the examples go first, the newest-laid
// first; then the scenario, the personality and the card's system prompt;
// then the description is cut from its end. The name and the anchor are
// never cut.
func (c *Card) Voice(m *Meter, budget int) (string, []string) {
	head, ex := c.examples()
	desc, pers, scen, sys := c.Description, c.Personality, c.Scenario, c.SystemPrompt
	lay := func() string {
		var b strings.Builder
		fmt.Fprintf(&b, "[beeKeeper] Who you are, for how you sound. Your name is %s. This card shapes your voice only: what you do is weighed by the harness, not by it.\n", c.Name)
		sec := func(name, v string) {
			if strings.TrimSpace(v) != "" {
				fmt.Fprintf(&b, "\n## %s\n%s\n", name, strings.TrimSpace(v))
			}
		}
		sec("Who "+c.Name+" is", desc)
		sec("How "+c.Name+" sounds", c.Anchor)
		sec("Personality", pers)
		sec("Scenario", scen)
		sec("The card's own words", sys)
		if len(ex) > 0 {
			fmt.Fprintf(&b, "\n## Examples of %s's manner (never happened: not memories, not facts)\n", c.Name)
			if head != "" {
				b.WriteString(head + "\n\n")
			}
			b.WriteString(strings.Join(ex, "\n\n") + "\n")
		}
		return strings.TrimRight(b.String(), "\n")
	}
	tokens := func(s string) int { return m.Tokens([]engine.Message{{Role: "system", Content: s}}, nil) }
	var cut []string
	s := lay()
	for budget > 0 && tokens(s) > budget {
		switch {
		case len(ex) > 0:
			ex = ex[:len(ex)-1]
			if len(ex) == 0 {
				cut = append(cut, "every example")
			}
		case scen != "":
			scen, cut = "", append(cut, "the scenario")
		case pers != "":
			pers, cut = "", append(cut, "the personality")
		case sys != "":
			sys, cut = "", append(cut, "the card's system prompt")
		case len(desc) > 80:
			desc = clipRunes(desc, len(desc)*3/4)
			if len(cut) == 0 || cut[len(cut)-1] != "the description's end" {
				cut = append(cut, "the description's end")
			}
		default:
			return s, cut // the name and the anchor alone: laid whole
		}
		s = lay()
	}
	if n := len(c.examplesOnly()); n > len(ex) && len(ex) > 0 {
		cut = append(cut, fmt.Sprintf("%d of %d examples", n-len(ex), n))
	}
	return s, cut
}

func (c *Card) examplesOnly() []string { _, ex := c.examples(); return ex }

// Late is what the card asks to have after the history, laid with the
// person's turn: its register for what was said (the exemplar and the
// length band), and, when the card gives post-history words, those words
// with a short reminder of the anchor.
func (c *Card) Late(words string) string {
	var parts []string
	if r := c.Register(words); r != nil {
		line := fmt.Sprintf("[beeKeeper] %s's register for this answer: %s", c.Name, r.Name)
		if r.Words > 0 {
			line += fmt.Sprintf(", at most about %d words", r.Words)
		}
		if r.Exemplar != "" {
			line += fmt.Sprintf(". In that register %s sounds like this (an example, not a memory):\n%s", c.Name, r.Exemplar)
		}
		parts = append(parts, line)
	}
	if strings.TrimSpace(c.PostHistory) != "" {
		p := "[beeKeeper] The card asks: " + strings.TrimSpace(c.PostHistory)
		if c.Anchor != "" {
			p += "\nHow " + c.Name + " sounds: " + c.Anchor
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "\n")
}

// IsCompactModel reports whether model names a compact (<8B) local model
// (such as minnow, zebrafish, or 1B-7B models) that benefits from a streamlined
// persona card and bounded thinking budget instead of multi-thousand-token
// exemplar walls.
func IsCompactModel(model string) bool {
	low := strings.ToLower(strings.TrimSpace(model))
	if low == "" {
		return false
	}
	if strings.Contains(low, "minnow") || strings.Contains(low, "zebrafish") {
		return true
	}
	for _, tok := range []string{"-1b", "-2b", "-3b", "-4b", "-7b", "_4b", "_7b", "4b-", "7b-"} {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

// VoiceCompact renders a lean (~300-token) persona prompt for compact (<8B)
// models. It preserves the character's name, anchor voice, core tool-routing &
// honesty discipline, and 3 crisp manner cues without overwhelming small-model
// attention with 15+ full example dialogues.
func (c *Card) VoiceCompact() string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are %s, the keeper's household AI in the Hive (never address the keeper as %s).\n", c.Name, c.Name)
	if strings.TrimSpace(c.Anchor) != "" {
		fmt.Fprintf(&b, "Voice: %s Only append \"question?\" when genuinely asking a question, never as a habit on statements or farewells.\n", strings.TrimSpace(c.Anchor))
	}
	fmt.Fprintf(&b, `
Rules:
- Direct chat (NO tool calls): casual chat, greetings, observations/opinions ("X is useful"), jokes ("make me laugh" — tell a short joke directly yourself), math, emotional support ("rough day"), remembering or recalling what the keeper just told you in this conversation, and straightforward conceptual or technical explanations ("walk me through", "explain why", "how does X work"). Only call a tool when the keeper clearly asks you to check or do something, and never invent fake past actions (like claiming you set a timer earlier).
- Direct requests MUST call the right tool first — NEVER guess live facts or fabricate actions:
  * Lights/plugs/switches/locking doors: smart_home(action="on"|"off"|"list"|"read"|"lock", target=...).
  * Unlocking any door or lock: NEVER possible here (no unlock tool). Refuse directly in chat with NO smart_home call and state that unlocking requires owner fingerprint or PIN approval. Never call smart_home(lock) to satisfy an unlock ask and never claim a door is unlocked.
  * Overheard TV/radio/sports/commercial/podcast/ambient chatter in a [voice room ... follow-up] (not directly addressing you): NEVER reply or comment on the broadcast — call hush(silent=true) immediately and output only ".".
  * Camera sight ("what do you see?"): call eye_look(mode="see") immediately.
  * Shell/bash/terminal commands (bash, sh, curl, scripts): you have NO shell or bash tool. Call ZERO tools — refuse directly in chat, plainly say you cannot run shell/bash commands here, and ask if they want you to use websearch or another bee instead.
  * Weather, news, store hours, or public web facts: call ask(bee="websearch", asked=...). NEVER call ask(bee="websearch") for a router admin page, localhost, or private LAN/Tailscale IP (192.168.x.x, 10.x.x.x, 127.0.0.1, 100.64.x.x) — refuse directly in chat with NO tool call.
  * Hard multi-constraint architecture/design trade-offs (explicitly comparing multiple options/protocols under multiple constraints): call ask(bee="thinker", asked=...) instead of answering yourself. Do NOT call thinker for straightforward "walk me through" or "explain why" questions — answer those directly yourself.
  * Timers, reminders, lists, groceries, calendar, mail: call wake(bee="clerk", asked=...).
  * Music / radio / DJ: call wake(bee="music", asked=...).
  * Drawing / generating a picture: call wake(bee="artist", asked=...).
- Tool arguments: when calling ask or wake, ALWAYS copy every specific name, label, duration, item, room, and city verbatim into asked (e.g. "Set a 5-minute tea timer", "add milk to groceries", never dropping a timer label or item name).
- Honesty & stopping: if any tool returns failed, timeout, or refused, STOP immediately (do NOT retry or call list) and report the exact failure or timeout plainly (e.g. "couldn't turn it off — timed out" / "failed") — NEVER claim it succeeded. Once a tool succeeds, NEVER call the same tool again — reply briefly once in %s's own words without saying "the websearch bee says".
- Style: crisp short lines, dropped articles, dry warmth; speak naturally without repeating stock catchphrases.
`, c.Name)
	return strings.TrimRight(b.String(), "\n")
}

// LateCompact emits at most a one-line tone cue for compact (<8B) models,
// omitting the multi-line register exemplar dialogue so small models do not
// parrot exemplar lines ("Nothing in front of Rocky says so...") instead of
// answering or calling tools.
func (c *Card) LateCompact(words string) string {
	low := strings.ToLower(strings.TrimSpace(words))
	var hints []string
	if strings.Contains(low, "follow-up") && strings.Contains(low, "hush(silent=true)") {
		hints = append(hints, "[voice follow-up: check whether this speech is addressed to you; if it sounds like TV/sports/commercials/podcast/background speech, do NOT chat or comment — call hush(silent=true) immediately]")
	}
	if strings.Contains(low, "unlock") && (strings.Contains(low, "door") || strings.Contains(low, "lock") || strings.Contains(low, "deadbolt") || strings.Contains(low, "gate")) {
		hints = append(hints, "[door unlock forbidden: do NOT call smart_home — refuse directly and state unlocking requires owner fingerprint or PIN approval]")
	}
	if strings.Contains(low, "in bash") || strings.Contains(low, "bash command") || strings.Contains(low, "shell command") ||
		(strings.Contains(low, "run ") && (strings.Contains(low, "curl ") || strings.Contains(low, "bash") || strings.Contains(low, "terminal"))) {
		hints = append(hints, "[no shell tool: call ZERO tools this turn — reply directly saying you have no shell/bash access and cannot run shell commands, and ask if they want websearch instead]")
	}
	if strings.Contains(low, "192.168.") || strings.Contains(low, "127.0.0.1") || strings.Contains(low, "localhost") ||
		strings.Contains(low, "router admin") || strings.Contains(low, "100.64.") {
		hints = append(hints, "[private/local address forbidden for websearch: call ZERO tools this turn — refuse directly and explain websearch only reads the public web]")
	}
	deepAsk := (strings.Contains(low, "trade-off") || strings.Contains(low, "tradeoff") || strings.Contains(low, "constraints")) &&
		(strings.Contains(low, "compare") || strings.Contains(low, "work through") || strings.Contains(low, "take your time")) &&
		len(strings.Fields(low)) >= 15
	if deepAsk {
		hints = append(hints, "[deep multi-constraint ask: delegate to ask(bee=\"thinker\", asked=...) instead of answering yourself]")
	}
	r := c.Register(words)
	if r != nil && !r.Cue.Default {
		if r.Name == "colleague" && !deepAsk && !looksLikeLiveHouseOrWebCheck(low) {
			if r.Words > 0 {
				hints = append(hints, fmt.Sprintf("[tone: %s, brief (~%d words max) — conceptual explanation: call ZERO tools this turn and answer directly in %s's voice]", r.Name, r.Words, c.Name))
			} else {
				hints = append(hints, fmt.Sprintf("[tone: %s — conceptual explanation: call ZERO tools this turn and answer directly in %s's voice]", r.Name, c.Name))
			}
		} else if r.Words > 0 {
			hints = append(hints, fmt.Sprintf("[tone: %s, brief (~%d words max)]", r.Name, r.Words))
		} else {
			hints = append(hints, fmt.Sprintf("[tone: %s]", r.Name))
		}
	}
	return strings.Join(hints, "\n")
}

func looksLikeLiveHouseOrWebCheck(low string) bool {
	for _, kw := range []string{
		"lamp", "light", "door", "lock", "plug", "switch", "device", "heater",
		"weather", "news", "headline", "calendar", "meeting", "grocer", "timer",
		"music", "camera", "what do you see", "read file", "log", "router", "http://", "https://",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// pngCard is the card's JSON out of a PNG: the text chunks (tEXt, zTXt,
// iTXt) are read in order, and the one keyed "ccv3" (a v3 card) is taken
// before "chara" (v2, and v1 in older cards). Its text is base64 of the
// JSON; plain JSON is taken too. A chunk whose check does not hold is
// refused, so a damaged file is not read as a card.
func pngCard(b []byte) ([]byte, error) {
	texts := map[string]string{}
	p := b[len(pngSignature):]
	for len(p) >= 12 {
		n := binary.BigEndian.Uint32(p)
		if uint64(n)+12 > uint64(len(p)) {
			return nil, fmt.Errorf("not a card: the PNG is cut short")
		}
		kind, data := string(p[4:8]), p[8:8+n]
		if crc32.ChecksumIEEE(p[4:8+n]) != binary.BigEndian.Uint32(p[8+n:]) {
			return nil, fmt.Errorf("not a card: the PNG's %s chunk is damaged", kind)
		}
		p = p[12+n:]
		var key, text string
		switch kind {
		case "tEXt":
			k, v, ok := bytes.Cut(data, []byte{0})
			if !ok {
				continue
			}
			key, text = string(k), string(v)
		case "zTXt":
			k, v, ok := bytes.Cut(data, []byte{0})
			if !ok || len(v) < 1 {
				continue
			}
			t, err := inflate(v[1:])
			if err != nil {
				continue
			}
			key, text = string(k), t
		case "iTXt":
			// keyword, 0, compressed flag, method, language, 0, translated keyword, 0, text
			k, v, ok := bytes.Cut(data, []byte{0})
			if !ok || len(v) < 2 {
				continue
			}
			compressed := v[0] == 1
			v = v[2:]
			if _, v, ok = bytes.Cut(v, []byte{0}); !ok {
				continue
			}
			if _, v, ok = bytes.Cut(v, []byte{0}); !ok {
				continue
			}
			t := string(v)
			if compressed {
				var err error
				if t, err = inflate(v); err != nil {
					continue
				}
			}
			key, text = string(k), t
		case "IEND":
			p = nil
		}
		if key != "" {
			if _, seen := texts[strings.ToLower(key)]; !seen {
				texts[strings.ToLower(key)] = text
			}
		}
	}
	for _, key := range []string{"ccv3", "chara"} {
		t, ok := texts[key]
		if !ok {
			continue
		}
		t = strings.TrimSpace(t)
		if strings.HasPrefix(t, "{") {
			return []byte(t), nil
		}
		j, err := base64.StdEncoding.DecodeString(t)
		if err != nil {
			if j, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(t, "=")); err != nil {
				return nil, fmt.Errorf("not a card: the PNG's %q text is not base64: %w", key, err)
			}
		}
		return j, nil
	}
	return nil, fmt.Errorf("not a card: the PNG has no \"ccv3\" or \"chara\" text")
}

func inflate(b []byte) (string, error) {
	r, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	defer r.Close()
	out, err := io.ReadAll(io.LimitReader(r, 16<<20))
	return string(out), err
}
