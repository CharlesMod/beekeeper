// Command contact is first contact with an engine: one small conversation
// and one tool call through beeKeeper's client, printing what the model
// does with each: whether it calls as a call or writes the call as text,
// whether it obeys a required call, and how it reads a result laid in the
// user message against one laid as a tool turn. With no -engine it runs on
// the stand-in. Against a real engine:
//
//	EASY_ENGINE_TOKEN=... go run ./examples/contact -engine http://127.0.0.1:47610
//
// The token is taken from the environment and never printed. It asserts
// nothing.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
)

func main() {
	url := flag.String("engine", "", "an easyEngine (or a llama-server route) to ask; none: the stand-in")
	flag.Parse()
	ctx := context.Background()
	var eng engine.Engine = standin.New(8192)
	if *url != "" {
		eng = engine.NewEasy(*url, os.Getenv("EASY_ENGINE_TOKEN"))
	}
	share, err := eng.Attach(ctx, engine.Profile{Name: "beekeeper-contact", Slots: 1, MinSlots: 1, CtxMax: 8192, CtxFloor: 4096})
	if err != nil {
		fmt.Println("attach:", err)
		os.Exit(1)
	}
	fmt.Printf("=== attach: context %d a slot, %d slots, model %q, usable %v (%s)\n", share.Context, share.Slots, share.Model, share.Usable, share.Why)

	ask := func(title string, q engine.Request) engine.Reply {
		q.MaxTokens, q.Sampler = 300, "rp"
		rep, err := eng.Chat(ctx, q, nil)
		fmt.Printf("\n=== %s\n", title)
		if err != nil {
			fmt.Println("    error:", err)
			return rep
		}
		fmt.Printf("    finish %q; read %d, cached %d, made %d\n", rep.Finish, rep.Numbers.Prompt, rep.Numbers.Cached, rep.Numbers.Completion)
		if rep.Reasoning != "" {
			fmt.Printf("    reasoning: %q\n", clip(rep.Reasoning))
		}
		fmt.Printf("    words: %q\n", clip(rep.Content))
		for _, c := range rep.ToolCalls {
			fmt.Printf("    a native call: %s %s\n", c.Function.Name, c.Function.Arguments)
		}
		ans := keeper.Read(rep, []keeper.Act{read}, keeper.Defaults())
		for _, p := range ans.Proposals {
			how := "native"
			if len(rep.ToolCalls) == 0 {
				how = "read out of the words"
			}
			fmt.Printf("    keeper reads a call (%s): %s\n", how, p.Signature())
		}
		if ans.Broken != "" {
			fmt.Printf("    keeper: broken (%s)\n", ans.Broken)
		}
		return rep
	}

	sys := engine.Message{Role: "system", Content: "You are talking with a person. Answer plainly and briefly. You may use the acts offered when the person's request needs one."}
	ask("1. a small conversation", engine.Request{Messages: []engine.Message{sys, {Role: "user", Content: "hey, how's it going?"}}})

	tools := []engine.Tool{read.Tool()}
	q := []engine.Message{sys, {Role: "user", Content: "What is the first line of notes.txt?"}}
	auto := ask("2. a tool offered (tool_choice auto)", engine.Request{Messages: q, Tools: tools, ToolChoice: "auto"})
	ask("3. a call required (tool_choice required)", engine.Request{Messages: q, Tools: tools, ToolChoice: "required"})

	// The result, laid two ways after the model's call.
	call := engine.ToolCall{ID: "call_1", Type: "function"}
	call.Function.Name, call.Function.Arguments = "read", `{"path": "notes.txt"}`
	if len(auto.ToolCalls) > 0 {
		call = auto.ToolCalls[0]
	}
	result := "[beeKeeper] read: ran (settled by receipt)\n<data from=\"read notes.txt\">\nThe bins go out on Tuesday.\n</data>"
	asTool := append(append([]engine.Message{}, q...), engine.Message{Role: "assistant", ToolCalls: []engine.ToolCall{call}},
		engine.Message{Role: "tool", ToolCallID: call.ID, Name: call.Function.Name, Content: result})
	ask("4. the result laid as a tool turn", engine.Request{Messages: asTool, Tools: tools, ToolChoice: "auto"})
	b, _ := json.Marshal(map[string]any{"path": "notes.txt"})
	asUser := append(append([]engine.Message{}, q...), engine.Message{Role: "assistant", Content: "[beeKeeper] you called read " + string(b)},
		engine.Message{Role: "user", Content: "[beeKeeper] What your acts returned, in the order you called them:\n\n" + result})
	ask("5. the result laid in the user message", engine.Request{Messages: asUser, Tools: tools, ToolChoice: "auto"})
}

var read = keeper.Act{Name: "read", Realm: "system", Says: "Read a text file and give its lines.",
	Params: []keeper.Param{{Name: "path", Kind: "text", Says: "the file's path", Required: true}}}

func clip(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " / ")
	if len(s) > 300 {
		return s[:297] + "..."
	}
	return s
}
