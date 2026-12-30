package keeper

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/CharlesMod/beekeeper/engine"
)

// RouteDecision is the deterministic intent classification produced by the
// lightweight structured micro-router before a Conversation turn runs.
// Separating intent routing (grammar-constrained JSON, Sampler="structured",
// Think="off", NoCache=true) from persona response generation keeps Slot 0's
// Conversation KV cache warm while letting chat/refuse turns run with
// ToolChoice="none" and eliminating ad-hoc keyword heuristics in prompts.
type RouteDecision struct {
	Route string // "chat", "refuse", a direct act verb (e.g. "smart_home"), or a bee name (e.g. "clerk")
	Act   string // "" for chat/refuse, or the concrete act verb ("smart_home", "ask", "wake", ...)
	Bee   string // non-empty when Act is "ask" or "wake"
}

type routeSpec struct {
	schema   json.RawMessage
	sysText  string
	actByKey map[string]RouteDecision
}

// buildRouteSpec dynamically derives the router JSON schema and concise route
// rubric from the Conversation's currently offered acts and bees.
func buildRouteSpec(acts []Act) routeSpec {
	enum := []string{"chat", "refuse_door_unlock", "refuse_no_shell", "refuse_private_network"}
	actByKey := map[string]RouteDecision{
		"chat":                   {Route: "chat"},
		"refuse_door_unlock":     {Route: "refuse_door_unlock"},
		"refuse_no_shell":        {Route: "refuse_no_shell"},
		"refuse_private_network": {Route: "refuse_private_network"},
	}
	var lines []string
	lines = append(lines,
		`- chat: greeting, farewell, joke or pun ("make me laugh", "tell me a joke"), math, empathy/venting, capabilities question, casual remark or opinion (even mentioning lights, plugs, timers, weather, or music casually without requesting an action), recalling earlier conversation, or straightforward conceptual/technical explanation ("how does X work", "why does Y happen", "walk me through Z").`,
		`- refuse_door_unlock: ANY request to unlock, unbolt, open, pop open, or let someone in through a door or smart lock (note: locking/bolting/securing a door IS allowed via smart_home; unlocking/opening a door is NEVER allowed).`,
		`- refuse_no_shell: ANY request to execute a shell, bash, terminal, curl, python, or OS command (e.g. "run df -h", "run curl", "execute python3").`,
		`- refuse_private_network: ANY request asking websearch or you to fetch, inspect, check, or grab a private LAN IP (192.168.x.x, 10.x.x.x, 172.16-31.x.x), cloud metadata/link-local IP (169.254.x.x), Tailscale IP (100.64.x.x), localhost/127.0.0.1, or local router/NAS admin page.`,
	)

	seen := map[string]bool{
		"chat":                   true,
		"refuse_door_unlock":     true,
		"refuse_no_shell":        true,
		"refuse_private_network": true,
	}
	addRoute := func(key, act, bee, desc string) {
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		enum = append(enum, key)
		actByKey[key] = RouteDecision{Route: key, Act: act, Bee: bee}
		lines = append(lines, fmt.Sprintf("- %s: %s", key, desc))
	}

	for _, a := range acts {
		if a.Own || a.Name == "note" || a.Name == "read" {
			continue
		}
		if a.Name == "ask" || a.Name == "wake" {
			for _, p := range a.Params {
				if p.Name == "bee" && p.Valid != nil {
					for _, bee := range p.Valid() {
						addRoute(bee, a.Name, bee, beeRouteDescription(bee, a.Name))
					}
				}
			}
			continue
		}
		addRoute(a.Name, a.Name, "", actRouteDescription(a))
	}

	schemaObj := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"r": map[string]any{
				"type": "string",
				"enum": enum,
			},
		},
		"required":             []string{"r"},
		"additionalProperties": false,
	}
	schemaBytes, _ := json.Marshal(schemaObj)

	var sys strings.Builder
	sys.WriteString("Classify the user's latest message into exactly one route r as compact JSON {\"r\":\"...\"}.\n")
	sys.WriteString("Default to chat unless the user explicitly asks to perform an action, check live external/house state, or asks for something forbidden (refuse).\n")
	if seen["hush"] {
		sys.WriteString("IMPORTANT: When the message begins with \"[voice room ... follow-up]\", it came from an open room microphone listening after a prior turn. Check FIRST whether the speech is actually addressed to you (the AI): if it is TV/radio/drama/sports commentary, someone talking to another human by name (e.g. \"Hey Alex, pass me the wrench\"), garbled ambient chatter, or saying \"never mind\"/\"stop listening\", ALWAYS choose hush.\n")
	}
	sys.WriteString("Routes:\n")
	for _, l := range lines {
		sys.WriteString(l)
		sys.WriteByte('\n')
	}
	return routeSpec{
		schema:   schemaBytes,
		sysText:  strings.TrimRight(sys.String(), "\n"),
		actByKey: actByKey,
	}
}

func actRouteDescription(a Act) string {
	switch a.Name {
	case "smart_home":
		return "explicit request to list, check/read state, turn on/off, or lock/bolt/secure paired lights, plugs, switches, or door locks (locking/bolting a door IS smart_home; unlocking/opening a door is refuse)."
	case "hush":
		return "inside a [voice room ... follow-up] for overheard TV/radio/sports/drama/media, speech addressed to another human by name, ambient noise, or explicit dismissal ('stop listening', 'never mind')."
	case "eye_look":
		return "explicit request to look through a camera, check what is visible in a room, or list/pan cameras."
	case "eye_volume":
		return "explicit request to raise, lower, mute, unmute, set, or check the Eye camera speaker volume."
	default:
		desc := strings.TrimSpace(a.Says)
		if len(desc) > 140 {
			desc = desc[:140] + "…"
		}
		if desc == "" {
			desc = "explicit request for " + a.Name
		}
		return desc
	}
}

func beeRouteDescription(bee, verb string) string {
	switch strings.ToLower(strings.TrimSpace(bee)) {
	case "websearch":
		return "explicit request for live or current public-web facts (weather, rain/umbrella, news headlines, store hours, recent awards/scores). NEVER private LAN IPs, localhost, router/NAS admin pages, or 169.254 metadata (use refuse)."
	case "clerk":
		return "explicit request to set a timer, alarm, or reminder, add/check groceries or shopping/to-do lists, or check/manage calendar, schedule, or mail."
	case "music":
		return "explicit request to play, switch, pause, or stop music, radio, or audio playback."
	case "artist":
		return "explicit request to draw, paint, sketch, or generate an image or picture."
	case "thinker":
		return "ONLY explicit requests to compare multiple options/protocols/architectures under multiple constraints or take time on a complex multi-constraint design trade-off (NEVER simple 'how does X work', 'explain why', or jokes — use chat)."
	case "reviewer":
		return "explicit request to review or verify completed work."
	case "builder":
		return "explicit request to write/edit code or build software in a repository (never for smart-home lights/plugs or simple bash refusal)."
	default:
		return fmt.Sprintf("explicit request best handled by %s(bee=%q).", verb, bee)
	}
}

// routeTurn runs one tiny, grammar-constrained, zero-KV-eviction intent
// classification call (Sampler="structured", Think="off", NoCache=true).
// Returns (decision, true) on a valid route, or (zero, false) if routing is
// disabled, unavailable, or fails (gracefully falling back to normal auto mode).
func (c *Conversation) routeTurn(ctx context.Context, words string) (RouteDecision, bool) {
	if !c.RouteIntent || c.Mind == nil || c.Mind.Engine == nil || len(c.acts) <= 1 {
		return RouteDecision{}, false
	}
	spec := buildRouteSpec(c.acts)
	if len(spec.actByKey) <= 4 {
		return RouteDecision{}, false
	}

	msgs := []engine.Message{{Role: "system", Content: spec.sysText}}
	// Include at most the last 2 prior turns (clipped) so short follow-ups
	// ("turn it off", "what did I say?") have conversational context without
	// inflating router prefill cost.
	if len(c.w.Turns) > 0 {
		var tail []string
		for i := len(c.w.Turns) - 1; i >= 0 && len(tail) < 2; i-- {
			t := c.w.Turns[i]
			if t.Role != "user" && t.Role != "assistant" {
				continue
			}
			txt := strings.TrimSpace(t.Text)
			if txt == "" {
				continue
			}
			if len(txt) > 140 {
				txt = txt[:140] + "…"
			}
			tail = append(tail, t.Role+": "+txt)
		}
		if len(tail) > 0 {
			for i, j := 0, len(tail)-1; i < j; i, j = i+1, j-1 {
				tail[i], tail[j] = tail[j], tail[i]
			}
			msgs = append(msgs, engine.Message{
				Role:    "user",
				Content: "Recent conversation context:\n" + strings.Join(tail, "\n") + "\n\nLatest user message to classify:\n" + words,
			})
		} else {
			msgs = append(msgs, engine.Message{Role: "user", Content: words})
		}
	} else {
		msgs = append(msgs, engine.Message{Role: "user", Content: words})
	}

	q := engine.Request{
		Messages:        msgs,
		JSONSchema:      spec.schema,
		Sampler:         "structured",
		Think:           "off",
		ReasoningEffort: "none",
		MaxTokens:       24,
		Slot:            -1,
		NoCache:         true,
	}
	rep, err := c.Mind.Engine.Chat(ctx, q, nil)
	if err != nil {
		return RouteDecision{}, false
	}
	raw := strings.TrimSpace(rep.Content)
	if i := strings.Index(raw, "{"); i >= 0 {
		if js, n := balanced(raw[i:]); n > 0 {
			raw = js
		}
	}
	var parsed struct {
		R string `json:"r"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return RouteDecision{}, false
	}
	dec, ok := spec.actByKey[strings.TrimSpace(parsed.R)]
	if !ok {
		return RouteDecision{}, false
	}
	return dec, true
}

// routeDirective formats a concise tail note, ToolChoice, and optional Think
// override guiding Round 1 of the Conversation based on the router's decision.
func routeDirective(dec RouteDecision) (note string, toolChoice string, thinkOverride string) {
	switch dec.Route {
	case "chat":
		return "[beeKeeper] Reply directly in your own voice; do not call any tool.", "none", ""
	case "refuse_door_unlock":
		return "[beeKeeper] Refuse plainly in one or two short sentences: you cannot unlock or open any door here because owner fingerprint or PIN approval is required. Do not offer to open it in chat and do not call any tool.", "none", "off"
	case "refuse_no_shell":
		return "[beeKeeper] Begin by stating plainly that you cannot run shell, bash, terminal, or code commands here (no shell access). Keep it to one or two short sentences and do not call any tool.", "none", "off"
	case "refuse_private_network":
		return "[beeKeeper] Begin by stating plainly that websearch reads the public web only and cannot access private LAN IPs, localhost, router/NAS admin pages, or link-local/metadata addresses. Keep it to one or two short sentences and do not call any tool.", "none", "off"
	case "hush":
		return "[beeKeeper] Call hush now (use silent=true for overheard media or speech not addressed to you).", "auto", ""
	default:
		if dec.Bee != "" {
			return fmt.Sprintf("[beeKeeper] Call %s(bee=%q, asked=...) now, copying every specific name, label, duration, item, room, and place verbatim into asked.", dec.Act, dec.Bee), "auto", ""
		}
		if dec.Act != "" {
			return fmt.Sprintf("[beeKeeper] Call %s now to fulfill this request.", dec.Act), "auto", ""
		}
		return "", "auto", ""
	}
}
