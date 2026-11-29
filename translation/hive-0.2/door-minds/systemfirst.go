package minds

// systemfirst.go: how a thread is laid to a mind whose template takes a
// system turn only first (Mind.SystemFirst, read from its engine as it was
// served). It must never move the first turn, drop a turn's words, or lay
// one thread two ways to one mind, so the engine's cache of what it laid
// holds from call to call.

import (
	"encoding/json"
	"maps"
)

// headSystem is a thread's turns as such a mind can take them: each system
// turn after the first is laid at the head of the person's turn after it,
// a line apart, or as a person's turn of its own where none follows it.
// Turns it cannot read are sent as they came, for the engine to answer.
func headSystem(raw json.RawMessage) json.RawMessage {
	var turns []map[string]json.RawMessage
	if json.Unmarshal(raw, &turns) != nil {
		return raw
	}
	role := func(t map[string]json.RawMessage) (r string) {
		json.Unmarshal(t["role"], &r)
		return r
	}
	out := make([]map[string]json.RawMessage, 0, len(turns))
	for i := 0; i < len(turns); i++ {
		t := turns[i]
		if i == 0 || role(t) != "system" {
			out = append(out, t)
			continue
		}
		var said, words string
		if i+1 < len(turns) && role(turns[i+1]) == "user" &&
			json.Unmarshal(t["content"], &said) == nil && json.Unmarshal(turns[i+1]["content"], &words) == nil {
			t = maps.Clone(turns[i+1])
			t["content"], _ = json.Marshal(said + "\n" + words)
			i++
		} else {
			t = maps.Clone(t)
			t["role"] = json.RawMessage(`"user"`)
		}
		out = append(out, t)
	}
	laid, _ := json.Marshal(out)
	return laid
}
