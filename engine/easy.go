package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Easy is a client of easyEngine (or, failing an attach route, of a plain
// llama-server, whose served n_ctx is then the share). It speaks the
// engine's attach, its proxy's chat route, and its refusals.
type Easy struct {
	Base             string // e.g. http://127.0.0.1:47535 or http://127.0.0.1:47610/minds/bees
	Token            string // a bearer token, for a non-loopback engine
	Model            string // optional OpenAI model/mind id (for generic /v1 endpoints such as Hive gateway)
	Priority         string // optional X-Easy-Priority value (e.g. "keeper", "interactive", "worker", "background")
	Frame            string // optional X-Hive-Frame pin (e.g. "sprinter", "poe", "epona"; empty or "fastest" lets arbiter choose)
	StrictFrame      bool   // when true (and Frame is set), sends X-Hive-Frame-Strict: 1 so satellite calls never fall back onto the flagship
	Fallback         string // optional X-Hive-Fallback role/mind for automatic failover when primary frame yields
	Session          string // optional X-Hive-Session / prompt_cache_key for KV-cache stickiness across routed frames
	ReasoningEffort  string // optional default reasoning_effort ("off", "low", "medium", "high")
	ThinkingBudget   int    // optional hard cap on streamed reasoning tokens before think=off handoff (0 = unlimited)
	PreserveThinking bool   // when true, defaults chat_template_kwargs.preserve_thinking=true for KV-cache hits
	Client           *http.Client

	mu      sync.Mutex
	share   Share
	name    string
	changed chan struct{} // closed, and made anew, each time the share changes
	// prof and held are the last attach's, so the client attaches again when
	// the engine says it no longer knows the attachment (it restarted).
	prof Profile
	held context.Context
}

// NewEasy makes a client of the engine at base.
func NewEasy(base, token string) *Easy {
	return &Easy{Base: strings.TrimRight(base, "/"), Token: token, Client: &http.Client{}}
}

func (e *Easy) Share() Share {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.share
}

func (e *Easy) setShare(s Share) {
	e.mu.Lock()
	e.share = s
	if e.changed != nil {
		close(e.changed)
	}
	e.changed = make(chan struct{})
	e.mu.Unlock()
}

// shareChanged is closed when the share next changes.
func (e *Easy) shareChanged() <-chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.changed == nil {
		e.changed = make(chan struct{})
	}
	return e.changed
}

func (e *Easy) req(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, e.Base+path, rd)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Easy-Engine", "1")
	e.mu.Lock()
	attName := e.name
	e.mu.Unlock()
	if attName != "" {
		r.Header.Set("X-Easy-Client", attName)
	}
	if e.Token != "" {
		r.Header.Set("Authorization", "Bearer "+e.Token)
	}
	if e.Priority != "" {
		r.Header.Set("X-Easy-Priority", e.Priority)
	}
	if f := strings.TrimSpace(e.Frame); f != "" && !strings.EqualFold(f, "fastest") {
		r.Header.Set("X-Hive-Frame", f)
		if e.StrictFrame {
			r.Header.Set("X-Hive-Frame-Strict", "1")
		}
	}
	if fb := strings.TrimSpace(e.Fallback); fb != "" && !strings.EqualFold(fb, "none") {
		r.Header.Set("X-Hive-Fallback", fb)
	}
	if sess := strings.TrimSpace(e.Session); sess != "" {
		r.Header.Set("X-Hive-Session", sess)
	}
	return r, nil
}

type attachView struct {
	// Attachment is the engine's id for this use of it, which every later
	// call names in X-Easy-Client (not the client's own name).
	Attachment string `json:"attachment"`
	Status     string `json:"status"`
	End        string `json:"end"`
	Slots      struct {
		Want, Min, Given int
		Pending          bool
		Why              string `json:"why"`
	} `json:"slots"`
	Ctx struct {
		Asked int `json:"asked"`
		Given int `json:"given"`
	} `json:"ctx_per_slot"`
	Model struct {
		Selected string `json:"selected"`
		Usable   bool   `json:"usable"`
	} `json:"model"`
	Unserved string `json:"unserved"`
}

func (v attachView) share() Share {
	why := v.Slots.Why
	if v.Unserved != "" {
		why = v.Unserved
	}
	return Share{Slots: v.Slots.Given, Context: v.Ctx.Given, Asked: v.Ctx.Asked, Model: v.Model.Selected,
		Usable: v.Model.Usable, Pending: v.Slots.Pending, Why: why}
}

// RefreshShare returns the current share when usable, or re-attaches using the
// held lifetime context and profile when the previous attachment ended (e.g.
// after an easy-engine restart wiped Share.Context to 0).
func (e *Easy) RefreshShare(ctx context.Context) (Share, error) {
	e.mu.Lock()
	cur := e.share
	held := e.held
	prof := e.prof
	e.mu.Unlock()
	if cur.Context > 0 && cur.Usable {
		return cur, nil
	}
	if ctx != nil && ctx.Err() != nil {
		return cur, ctx.Err()
	}
	if held != nil && held.Err() == nil {
		return e.Attach(held, prof)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return e.props(ctx)
}

// Attach asks for a share with hold: true and keeps reading the held answer,
// so Share always says the newest share. The hold lasts as long as ctx.
func (e *Easy) Attach(ctx context.Context, p Profile) (Share, error) {
	e.mu.Lock()
	e.name = "" // the attach itself names no attachment
	e.prof, e.held = p, ctx
	e.mu.Unlock()
	prof := map[string]any{"slots": p.Slots, "min_slots": p.MinSlots,
		"ctx_per_slot": map[string]int{"max": p.CtxMax, "floor": p.CtxFloor}}
	if p.Reasoning != "" {
		prof["server"] = map[string]any{"reasoning": p.Reasoning}
	}
	if len(p.Prefer)+len(p.CanUse) > 0 {
		prof["models"] = map[string]any{"prefer": p.Prefer, "can_use": p.CanUse}
	}
	r, err := e.req(ctx, "POST", "/engine/v1/attach", map[string]any{"name": p.Name, "hold": true, "profile": prof})
	if err != nil {
		return Share{}, err
	}
	resp, err := e.Client.Do(r)
	if err != nil {
		return Share{}, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return e.props(ctx)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return Share{}, refusal(resp)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	if !sc.Scan() {
		resp.Body.Close()
		return Share{}, fmt.Errorf("attach: the engine said nothing")
	}
	var v attachView
	if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
		resp.Body.Close()
		return Share{}, fmt.Errorf("attach: %w", err)
	}
	att := v.Attachment
	e.mu.Lock()
	e.name = att // every later call names the attachment the engine gave
	e.mu.Unlock()
	e.setShare(v.share())
	go func() {
		defer resp.Body.Close()
		for sc.Scan() {
			var n attachView
			if json.Unmarshal(sc.Bytes(), &n) != nil {
				continue
			}
			e.mu.Lock()
			stillMine := e.name == att
			e.mu.Unlock()
			if !stillMine {
				return
			}
			if n.End != "" {
				e.setShare(Share{Why: "attachment ended: " + n.End})
				return
			}
			e.setShare(n.share())
		}
	}()
	return e.Share(), nil
}

// props reads a plain llama-server's served context, for an engine with no
// attach route. It is still what the server serves, never what a model
// advertises.
func (e *Easy) props(ctx context.Context) (Share, error) {
	r, err := e.req(ctx, "GET", "/props", nil)
	if err != nil {
		return Share{}, err
	}
	resp, err := e.Client.Do(r)
	if err != nil {
		return Share{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return e.fromOpenAIModel(ctx)
	}
	var p struct {
		NCtx int `json:"n_ctx"`
		Gen  struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
		Model string `json:"model_path"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&p); err != nil {
		return e.fromOpenAIModel(ctx)
	}
	n := p.Gen.NCtx
	if n == 0 {
		n = p.NCtx
	}
	s := Share{Slots: 1, Context: n, Model: p.Model, Usable: true, Why: "a plain model server: its served n_ctx"}
	e.setShare(s)
	return s, nil
}

// fromOpenAIModel reads context_length and slots from an OpenAI-compatible
// /v1/models/{id} or /v1/models endpoint (such as the Hive LLM gateway).
func (e *Easy) fromOpenAIModel(ctx context.Context) (Share, error) {
	root, mind := e.Base, e.Model
	if i := strings.Index(root, "/minds/"); i >= 0 {
		if mind == "" {
			mind = strings.Trim(root[i+len("/minds/"):], "/")
		}
		root = root[:i]
	}
	root = strings.TrimSuffix(strings.TrimRight(root, "/"), "/v1")
	get := func(path string) (*http.Response, error) {
		r, err := http.NewRequestWithContext(ctx, "GET", root+path, nil)
		if err != nil {
			return nil, err
		}
		if e.Token != "" {
			r.Header.Set("Authorization", "Bearer "+e.Token)
		}
		return e.Client.Do(r)
	}
	type modelRow struct {
		ID            string `json:"id"`
		ContextLength int    `json:"context_length"`
		Meta          struct {
			Slots int    `json:"slots"`
			Phase string `json:"phase"`
			Wakes bool   `json:"wakes"`
		} `json:"meta"`
	}
	var row modelRow
	if mind != "" {
		resp, err := get("/v1/models/" + url.PathEscape(mind))
		if err != nil {
			return Share{}, err
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&row) == nil && row.ID != "" {
			slots := max(1, row.Meta.Slots)
			ctxLen := row.ContextLength
			if ctxLen <= 0 {
				ctxLen = 32768
			}
			s := Share{Slots: slots, Context: ctxLen, Model: row.ID, Usable: true, Why: "OpenAI /v1/models/" + row.ID}
			e.setShare(s)
			return s, nil
		}
	}
	resp, err := get("/v1/models")
	if err != nil {
		return Share{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Share{}, fmt.Errorf("no attach route, no /props, and /v1/models answered %d", resp.StatusCode)
	}
	var list struct {
		Data []modelRow `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil || len(list.Data) == 0 {
		return Share{}, &Away{Code: "no_model", Why: fmt.Sprintf("no models served at %s/v1/models", root), Lifts: "a model is up and can answer"}
	}
	row = list.Data[0]
	for _, m := range list.Data {
		if m.ID == mind || (mind == "" && m.Meta.Phase == "ready") {
			row = m
			break
		}
	}
	slots := max(1, row.Meta.Slots)
	ctxLen := row.ContextLength
	if ctxLen <= 0 {
		ctxLen = 32768
	}
	s := Share{Slots: slots, Context: ctxLen, Model: row.ID, Usable: true, Why: "OpenAI /v1/models"}
	e.setShare(s)
	return s, nil
}

// refusal turns an engine's refusal into a typed fact.
func refusal(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var body struct {
		Code  string `json:"code"`
		Error any    `json:"error"`
		Msg   string `json:"message"`
		Lifts string `json:"lifts"`
	}
	_ = json.Unmarshal(b, &body)
	why := body.Msg
	switch x := body.Error.(type) {
	case string:
		why = x
	case map[string]any:
		if m, ok := x["message"].(string); ok {
			why = m
		}
		if c, ok := x["code"].(string); ok && body.Code == "" {
			body.Code = c
		}
	}
	if why == "" {
		why = strings.TrimSpace(string(b))
	}
	ra := time.Duration(0)
	if s := resp.Header.Get("Retry-After"); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			ra = time.Duration(n) * time.Second
		}
	}
	switch {
	case resp.StatusCode == http.StatusServiceUnavailable:
		a := &Away{Code: body.Code, Why: why, Lifts: body.Lifts, RetryAfter: ra}
		if a.Code == "" {
			a.Code = "no_model"
		}
		if a.Lifts == "" {
			switch a.Code {
			case "yielded":
				a.Lifts = "the program the card was handed to lets it go"
			case "no_room":
				a.Lifts = "the engine starts again with room for this client"
			default:
				a.Lifts = "a model is up and can answer"
			}
		}
		return a
	case resp.StatusCode == http.StatusTooManyRequests:
		if ra == 0 {
			ra = time.Second
		}
		return &Away{Code: "busy", Why: why, Lifts: "a slot is free", RetryAfter: ra}
	}
	return fmt.Errorf("engine answered %d: %s", resp.StatusCode, why)
}

// Chat makes one streamed call through the engine's proxy.
func (e *Easy) Chat(ctx context.Context, q Request, onDelta func(string)) (Reply, error) {
	body := map[string]any{
		"messages":       q.Messages,
		"stream":         true,
		"cache_prompt":   !q.NoCache,
		"id_slot":        ResolveSlot(q.Slot, q.PinSlot),
		"stream_options": map[string]any{"include_usage": true},
	}
	if model := strings.TrimSpace(q.Model); model != "" {
		body["model"] = model
	} else if e.Model != "" {
		body["model"] = e.Model
	}
	if cacheKey := strings.TrimSpace(q.ContextKey); cacheKey != "" {
		body["prompt_cache_key"] = cacheKey
	} else if cacheKey := strings.TrimSpace(e.Session); cacheKey != "" {
		body["prompt_cache_key"] = cacheKey
	}
	if len(q.Tools) > 0 {
		body["tools"] = q.Tools
	}
	if q.ToolChoice != "" && len(q.Tools) > 0 {
		body["tool_choice"] = q.ToolChoice
		if q.ToolChoice == "none" {
			// When tool parsing is disabled on a Tools-present prefix (e.g.
			// routed chat/refuse turns preserving KV warmth), stop immediately
			// if the model begins emitting raw tool-call XML so it never leaks
			// into text or voice TTS.
			body["stop"] = []string{"<tool_call>", "<|tool_call|>"}
		}
	}
	if q.MaxTokens > 0 {
		body["max_tokens"] = q.MaxTokens
	}
	if len(q.JSONSchema) > 0 {
		body["json_schema"] = q.JSONSchema
	}
	effort := strings.ToLower(strings.TrimSpace(q.ReasoningEffort))
	if effort == "" {
		effort = strings.ToLower(strings.TrimSpace(e.ReasoningEffort))
	}
	ctk := map[string]any{}
	switch q.Think {
	case "off":
		ctk["enable_thinking"] = false
		body["reasoning_effort"] = "none"
	case "on":
		ctk["enable_thinking"] = true
		if effort != "" && effort != "off" && effort != "none" && effort != "auto" {
			body["reasoning_effort"] = effort
		}
	default:
		switch effort {
		case "off", "none":
			ctk["enable_thinking"] = false
			body["reasoning_effort"] = "none"
		case "low", "medium", "high", "xhigh":
			ctk["enable_thinking"] = true
			body["reasoning_effort"] = effort
		}
	}
	if q.Think != "off" && effort != "off" && effort != "none" {
		if q.PreserveThinking != nil {
			ctk["preserve_thinking"] = *q.PreserveThinking
		} else if e.PreserveThinking {
			ctk["preserve_thinking"] = true
		}
	}
	if len(ctk) > 0 {
		body["chat_template_kwargs"] = ctk
	}

	budget := q.ThinkingBudget
	if budget <= 0 {
		budget = e.ThinkingBudget
	}
	if budget > 0 && q.MaxTokens > 0 && budget >= q.MaxTokens {
		// Never let ThinkingBudget exceed MaxTokens (otherwise Phase 1 hits
		// finish=length inside <think> before the budget cutoff can trigger).
		budget = max(16, q.MaxTokens/2)
		if budget >= q.MaxTokens {
			budget = max(1, q.MaxTokens-1)
		}
	}
	thinkingActive := q.Think == "on" || (q.Think == "" && (effort == "low" || effort == "medium" || effort == "high" || effort == "xhigh"))
	useBudget := budget > 0 && thinkingActive

	reqCtx := ctx
	var budgetCancel context.CancelFunc
	if useBudget {
		reqCtx, budgetCancel = context.WithCancel(ctx)
		defer budgetCancel()
	}

	r, err := e.req(reqCtx, "POST", "/v1/chat/completions", body)
	if err != nil {
		return Reply{}, err
	}
	if q.StrictFrame && r.Header.Get("X-Hive-Frame") != "" {
		r.Header.Set("X-Hive-Frame-Strict", "1")
	}
	if q.Sampler != "" {
		r.Header.Set("X-Easy-Sampler", q.Sampler)
	}
	if p := strings.TrimSpace(q.Priority); p != "" {
		r.Header.Set("X-Easy-Priority", p)
	}
	if q.ContextKey != "" {
		r.Header.Set("X-Context-Key", q.ContextKey)
		r.Header.Set("X-Hive-Session", q.ContextKey)
	}
	start := time.Now()
	var resp *http.Response
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			r, err = e.req(reqCtx, "POST", "/v1/chat/completions", body)
			if err != nil {
				return Reply{}, err
			}
			if q.StrictFrame && r.Header.Get("X-Hive-Frame") != "" {
				r.Header.Set("X-Hive-Frame-Strict", "1")
			}
			if q.Sampler != "" {
				r.Header.Set("X-Easy-Sampler", q.Sampler)
			}
			if p := strings.TrimSpace(q.Priority); p != "" {
				r.Header.Set("X-Easy-Priority", p)
			}
			if q.ContextKey != "" {
				r.Header.Set("X-Context-Key", q.ContextKey)
				r.Header.Set("X-Hive-Session", q.ContextKey)
			}
		}
		resp, err = e.Client.Do(r)
		if err != nil {
			if ctx.Err() != nil {
				return Reply{Finish: "stopped", Numbers: Numbers{Cached: -1, Took: time.Since(start)}}, nil
			}
			if attempt < 2 && isTransientTransportErr(err) {
				backoff := time.Duration(1500*(1<<attempt)) * time.Millisecond
				select {
				case <-ctx.Done():
					return Reply{Finish: "stopped", Numbers: Numbers{Cached: -1, Took: time.Since(start)}}, nil
				case <-time.After(backoff):
					continue
				}
			}
			return Reply{}, err
		}
		if (resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusGatewayTimeout) && attempt < 2 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			backoff := time.Duration(1500*(1<<attempt)) * time.Millisecond
			select {
			case <-ctx.Done():
				return Reply{Finish: "stopped", Numbers: Numbers{Cached: -1, Took: time.Since(start)}}, nil
			case <-time.After(backoff):
				continue
			}
		}
		break
	}
	e.mu.Lock()
	held, prof := e.held, e.prof
	e.mu.Unlock()
	if resp.StatusCode == http.StatusNotFound && held != nil && !q.again {
		// The engine no longer knows her attachment (it restarted): that
		// answer is the event to attach again, at once, and ask once more.
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if strings.Contains(string(b), "attachment_unknown") {
			if _, err := e.Attach(held, prof); err != nil {
				return Reply{}, fmt.Errorf("attach again after attachment_unknown: %w", err)
			}
			q.again = true
			return e.Chat(ctx, q, onDelta)
		}
		return Reply{}, fmt.Errorf("engine answered 404: %s", strings.TrimSpace(string(b)))
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return Reply{}, refusal(resp)
	}
	activeBudget := 0
	if useBudget {
		activeBudget = budget
	}
	safeDelta := wrapStripLeadingThinkClose(onDelta)
	rep1, budgetHit, err := e.read(reqCtx, resp, start, safeDelta, q.OnReasoning, q.OnTool, activeBudget, budgetCancel)
	resp.Body.Close()
	if err != nil || !budgetHit {
		rep1.Content = stripLeadingThinkClose(rep1.Content)
		return rep1, err
	}
	if ctx.Err() != nil {
		return Reply{Finish: "stopped", Reasoning: rep1.Reasoning, Numbers: Numbers{Cached: rep1.Numbers.Cached, Took: time.Since(start)}}, nil
	}
	// Phase 2: thinking hit ThinkingBudget before emitting content or a tool call.
	// Hand off with Think="off" and NoCache=true (so Phase 2's temporary think=off
	// system prompt does NOT evict Slot 0's warm thinking KV cache for the next turn)
	// while appending the clipped head+tail of the reasoning trace so the model acts
	// immediately on its latest conclusions.
	q2 := q
	q2.Think = "off"
	q2.ReasoningEffort = "none"
	q2.ThinkingBudget = 0
	q2.NoCache = true
	ptFalse := false
	q2.PreserveThinking = &ptFalse
	q2.Messages = appendThoughtBudgetHandoff(q.Messages, rep1.Reasoning)
	rep2, err := e.Chat(ctx, q2, onDelta)
	if err != nil {
		return rep2, err
	}
	rep2.Content = stripLeadingThinkClose(rep2.Content)
	if rep2.Reasoning == "" {
		rep2.Reasoning = rep1.Reasoning
	}
	rep2.Numbers.Took = time.Since(start)
	if rep2.Numbers.First > 0 {
		rep2.Numbers.First = rep1.Numbers.Took + rep2.Numbers.First
	}
	p1Comp := rep1.Numbers.Completion
	if p1Comp <= 0 {
		p1Comp = activeBudget
	}
	rep2.Numbers.Completion += p1Comp
	return rep2, nil
}

func wrapStripLeadingThinkClose(onDelta func(string)) func(string) {
	if onDelta == nil {
		return nil
	}
	leadBuf := ""
	leadDone := false
	return func(s string) {
		if leadDone {
			if strings.Contains(s, "</think>") {
				s = strings.ReplaceAll(s, "</think>", "")
				if s == "" {
					return
				}
			}
			onDelta(s)
			return
		}
		leadBuf += s
		trimmed := strings.TrimLeft(leadBuf, " \t\r\n")
		if trimmed == "" {
			return
		}
		if strings.HasPrefix("</think>", trimmed) && len(trimmed) < len("</think>") {
			return
		}
		leadDone = true
		if strings.HasPrefix(trimmed, "</think>") {
			rest := strings.TrimLeft(strings.ReplaceAll(trimmed[len("</think>"):], "</think>", ""), " \t\r\n")
			if rest != "" {
				onDelta(rest)
			}
			return
		}
		cleaned := strings.ReplaceAll(leadBuf, "</think>", "")
		if cleaned != "" {
			onDelta(cleaned)
		}
	}
}

func stripLeadingThinkClose(s string) string {
	s = strings.ReplaceAll(s, "</think>", "")
	return strings.TrimSpace(s)
}

func appendThoughtBudgetHandoff(msgs []Message, thought string) []Message {
	out := make([]Message, len(msgs))
	copy(out, msgs)
	clipped := strings.TrimSpace(thought)
	if runes := []rune(clipped); len(runes) > 1600 {
		// Keep both the initial framing and the latest conclusions at the tail
		// (where multi-step debugging turns arrive at their chosen next action).
		clipped = string(runes[:600]) + "\n…\n" + string(runes[len(runes)-950:])
	}
	note := "[Thinking budget reached — stop thinking and emit your tool call or concise final answer now.]"
	if clipped != "" {
		note = "[Thinking budget reached — stop thinking and emit your tool call or concise final answer now. Thought so far: " + clipped + "]"
	}
	if len(out) > 0 && out[len(out)-1].Role == "user" && len(out[len(out)-1].Parts) == 0 {
		out[len(out)-1].Content = strings.TrimRight(out[len(out)-1].Content, "\n") + "\n\n" + note
		return out
	}
	return append(out, Message{Role: "user", Content: note})
}

func isTransientTransportErr(err error) bool {
	if err == nil {
		return false
	}
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "eof") ||
		strings.Contains(s, "connection reset") ||
		strings.Contains(s, "broken pipe") ||
		strings.Contains(s, "connection refused")
}

// read reads a streamed answer. A stream that ends before its end (no
// "[DONE]" and no finish), a line that breaks, or the engine's own terminal
// event (the card yielded mid-reply, the model server gone) is an answer
// cut off: Finish "cut", with what was received and how it was cut, and no
// error, so a caller (or the fabric's door, carrying it to another machine)
// has the value and the words received, and decides.
func (e *Easy) read(ctx context.Context, resp *http.Response, start time.Time, onDelta func(string), onReasoning func(string), onTool func(int, string, string), thinkingBudget int, onBudgetHit func()) (Reply, bool, error) {
	if rawCtx := strings.TrimSpace(resp.Header.Get("X-Hive-Context-Length")); rawCtx != "" {
		if ctxLen, err := strconv.Atoi(rawCtx); err == nil && ctxLen > 0 {
			e.mu.Lock()
			attached := e.name != ""
			cur := e.share
			e.mu.Unlock()
			if !attached && (cur.Context != ctxLen || !cur.Usable) {
				model := strings.TrimSpace(resp.Header.Get("X-Hive-Mind"))
				if model == "" {
					model = cur.Model
				}
				if model == "" {
					model = e.Model
				}
				e.setShare(Share{
					Slots:   max(1, cur.Slots),
					Context: ctxLen,
					Model:   model,
					Usable:  true,
					Why:     "X-Hive-Context-Length",
				})
			}
		}
	}
	rep := Reply{Numbers: Numbers{
		Cached:       -1,
		ContextState: strings.TrimSpace(resp.Header.Get("X-Easy-Context-State")),
		Frame:        strings.TrimSpace(resp.Header.Get("X-Hive-Frame")),
	}}
	done := false
	budgetHit := false
	reasoningChunks := 0
	calls := map[int]*ToolCall{}
	var content, reasoning strings.Builder
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		line := sc.Text()
		data := ""
		if strings.HasPrefix(line, "data:") {
			data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		} else if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, `{"error"`) {
			data = trimmed
		} else {
			continue
		}
		if data == "[DONE]" {
			done = true
			break
		}
		var ch chunk
		if json.Unmarshal([]byte(data), &ch) != nil {
			continue
		}
		if ch.Error != nil { // the engine's terminal event: the answer ends here, cut
			rep.Finish, rep.Cut = "cut", ch.Error.summary()
			break
		}
		if ch.Object == "look.result" {
			continue
		}
		for _, c := range ch.Choices {
			if c.Delta.Content != "" {
				if rep.Numbers.First == 0 {
					rep.Numbers.First = time.Since(start)
				}
				content.WriteString(c.Delta.Content)
				if onDelta != nil {
					onDelta(c.Delta.Content)
				}
			}
			if rd := c.Delta.Reasoning; rd != "" {
				reasoning.WriteString(rd)
				reasoningChunks++
				if onReasoning != nil {
					onReasoning(rd)
				}
			} else if rd := c.Delta.ReasoningAlt; rd != "" {
				reasoning.WriteString(rd)
				reasoningChunks++
				if onReasoning != nil {
					onReasoning(rd)
				}
			}
			for _, tc := range c.Delta.ToolCalls {
				t := calls[tc.Index]
				if t == nil {
					t = &ToolCall{Type: "function"}
					calls[tc.Index] = t
				}
				if tc.ID != "" {
					t.ID = tc.ID
				}
				t.Function.Name += tc.Function.Name
				t.Function.Arguments += tc.Function.Arguments
				if rep.Numbers.First == 0 {
					rep.Numbers.First = time.Since(start) // her first move is a call: its first piece
				}
				if onTool != nil && (tc.Function.Name != "" || tc.Function.Arguments != "") {
					onTool(tc.Index, tc.Function.Name, tc.Function.Arguments)
				}
			}
			if c.Finish != "" {
				rep.Finish = c.Finish
			}
		}
		if ch.Timings != nil {
			rep.Numbers.Prompt = ch.Timings.PromptN + ch.Timings.CacheN
			rep.Numbers.Cached = ch.Timings.CacheN
			rep.Numbers.Completion = ch.Timings.PredictedN
			rep.Numbers.Reading = time.Duration(ch.Timings.PromptMS * float64(time.Millisecond))
		} else if ch.Usage != nil && rep.Numbers.Prompt == 0 {
			rep.Numbers.Prompt = ch.Usage.Prompt
			rep.Numbers.Completion = ch.Usage.Completion
			if ch.Usage.Details != nil {
				rep.Numbers.Cached = ch.Usage.Details.Cached
			}
		}
		if thinkingBudget > 0 && content.Len() == 0 && len(calls) == 0 && (reasoningChunks >= thinkingBudget || reasoning.Len()/4 >= thinkingBudget) {
			budgetHit = true
			if onBudgetHit != nil {
				onBudgetHit()
			}
			break
		}
	}
	rep.Content, rep.Reasoning = content.String(), reasoning.String()
	for i := 0; i < len(calls); i++ {
		if t := calls[i]; t != nil {
			rep.ToolCalls = append(rep.ToolCalls, *t)
		}
	}
	rep.Numbers.Took = time.Since(start)
	if budgetHit {
		return rep, true, nil
	}
	if ctx.Err() != nil {
		rep.Finish = "stopped"
		return rep, false, nil
	}
	if rep.Finish == "cut" {
		return rep, false, nil
	}
	if err := sc.Err(); err != nil && !errors.Is(err, context.Canceled) {
		rep.Finish, rep.Cut = "cut", "the line broke: "+err.Error()
		return rep, false, nil
	}
	if !done && rep.Finish == "" {
		rep.Finish, rep.Cut = "cut", "the stream ended before its end"
	}
	return rep, false, nil
}

type chunkError struct {
	Code    any    `json:"code"`
	Type    string `json:"type"`
	Message string `json:"message"`
}

func (e *chunkError) summary() string {
	var code string
	switch v := e.Code.(type) {
	case string:
		code = strings.TrimSpace(v)
	case float64:
		if v != 0 {
			code = strconv.FormatInt(int64(v), 10)
		}
	default:
		if v != nil {
			code = strings.TrimSpace(fmt.Sprint(v))
		}
	}
	msg := strings.TrimSpace(e.Message)
	if code != "" && msg != "" {
		return code + ": " + msg
	}
	if msg != "" {
		return msg
	}
	if code != "" {
		return code
	}
	return strings.TrimSpace(e.Type)
}

type chunk struct {
	Object string      `json:"object"`
	Error  *chunkError `json:"error"`
	Choices []struct {
		Delta struct {
			Content      string `json:"content"`
			Reasoning    string `json:"reasoning_content"`
			ReasoningAlt string `json:"reasoning"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		Finish string `json:"finish_reason"`
	} `json:"choices"`
	Timings *struct {
		PromptN    int     `json:"prompt_n"`
		PromptMS   float64 `json:"prompt_ms"`
		CacheN     int     `json:"cache_n"`
		PredictedN int     `json:"predicted_n"`
	} `json:"timings"`
	Usage *struct {
		Prompt     int `json:"prompt_tokens"`
		Completion int `json:"completion_tokens"`
		Details    *struct {
			Cached int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

// Look asks the engine's look route one question about pictures, streamed,
// so that a look cut off is read as a chat is. The route takes no grammar
// or schema: a shape is the caller's to hold the answer to.
func (e *Easy) Look(ctx context.Context, q Look) (Reply, error) {
	var imgs []map[string]string
	for _, p := range q.Pictures {
		im := map[string]string{"data": base64.StdEncoding.EncodeToString(p.Data)}
		if p.Label != "" {
			im["label"] = p.Label
		}
		imgs = append(imgs, im)
	}
	body := map[string]any{
		"images":       imgs,
		"question":     q.Question,
		"stream":       true,
		"cache_prompt": !q.NoCache,
		"id_slot":      ResolveSlot(q.Slot, q.PinSlot),
	}
	if q.MaxTokens > 0 {
		body["max_tokens"] = q.MaxTokens
	}
	if q.Detail != "" {
		body["detail"] = q.Detail
	}
	r, err := e.req(ctx, "POST", "/engine/v1/look", body)
	if err != nil {
		return Reply{}, err
	}
	start := time.Now()
	resp, err := e.Client.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return Reply{Finish: "stopped", Numbers: Numbers{Cached: -1}}, nil
		}
		return Reply{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		err := refusal(resp)
		if lookAbsent(err) {
			return e.lookByChat(ctx, q)
		}
		return Reply{}, err
	}
	rep, _, err := e.read(ctx, resp, start, nil, nil, nil, 0, nil)
	return rep, err
}

// lookAbsent says whether a refusal means the engine has no look route (a
// mind's base has none): a 404, or an answer that it cannot look.
func lookAbsent(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "answered 404") || strings.Contains(strings.ToLower(s), "cannot look")
}

// lookByChat asks the same question as one ordinary chat call, the pictures
// as image parts of the user message.
func (e *Easy) lookByChat(ctx context.Context, q Look) (Reply, error) {
	parts := []Part{{Type: "text", Text: q.Question}}
	for _, p := range q.Pictures {
		mime := http.DetectContentType(p.Data)
		if mime != "image/png" && mime != "image/jpeg" {
			mime = "image/png"
		}
		parts = append(parts, Part{Type: "image_url", ImageURL: &ImageURL{URL: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(p.Data)}})
	}
	return e.Chat(ctx, Request{Messages: []Message{{Role: "user", Parts: parts}}, JSONSchema: q.JSONSchema,
		Sampler: "structured", MaxTokens: q.MaxTokens, Slot: q.Slot, PinSlot: q.PinSlot, NoCache: q.NoCache}, nil)
}

// ErrNothingToWaitOn says the engine offers no event that would say the
// mind is back, to this client.
var ErrNothingToWaitOn = errors.New("the engine offers this client no event that says the mind is back")

// WaitBack waits on the engine's own word that what made the mind away has
// lifted, never on a clock (and never on Retry-After):
//   - no room: the share changing on the held attach stream;
//   - anything else (yielded, no model, busy): the engine's event stream,
//     until no yield stands and the phase is ready (for busy: until a
//     request ends, which frees a slot).
//
// The event stream is open to the engine's loopback listener and the
// owner's key only; a paired client is refused it, and then WaitBack says
// there is nothing to wait on (the engine's attach stream says nothing when
// the mind comes back; owed by easyEngine).
func (e *Easy) WaitBack(ctx context.Context, a *Away) error {
	if a.Code == "no_room" {
		ch := e.shareChanged()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
			return nil
		}
	}
	for {
		life, seq, st, err := e.facts(ctx)
		if err != nil {
			return err
		}
		if st.back(a.Code, false) {
			return nil
		}
		gap, err := e.follow(ctx, life, seq, st, a.Code)
		if err != nil || !gap {
			return err
		}
	}
}

// engineState is what WaitBack watches: whether a yield stands, the phase.
type engineState struct {
	yield bool
	phase string
}

func (s *engineState) back(code string, ended bool) bool {
	if code == "busy" {
		return ended
	}
	return !s.yield && (s.phase == "" || s.phase == "ready")
}

type engineEvent struct {
	Gap  bool            `json:"gap"`
	Seq  int64           `json:"seq"`
	Name string          `json:"name"`
	Gone bool            `json:"gone"`
	Body json.RawMessage `json:"body"`
}

func (s *engineState) see(ev engineEvent) (ended bool) {
	switch ev.Name {
	case "yield":
		s.yield = !ev.Gone
	case "phase":
		var b struct {
			Phase string `json:"phase"`
		}
		if json.Unmarshal(ev.Body, &b) == nil {
			s.phase = b.Phase
		}
	case "request":
		var b struct {
			What string `json:"what"`
		}
		return json.Unmarshal(ev.Body, &b) == nil && b.What == "end"
	}
	return false
}

func (e *Easy) facts(ctx context.Context) (string, int64, *engineState, error) {
	r, err := e.req(ctx, "GET", "/engine/v1/facts", nil)
	if err != nil {
		return "", 0, nil, err
	}
	resp, err := e.Client.Do(r)
	if err != nil {
		return "", 0, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, nil, fmt.Errorf("%w: the facts answered %d", ErrNothingToWaitOn, resp.StatusCode)
	}
	var f struct {
		Life  string        `json:"life"`
		Seq   int64         `json:"seq"`
		Facts []engineEvent `json:"facts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&f); err != nil {
		return "", 0, nil, fmt.Errorf("%w: %v", ErrNothingToWaitOn, err)
	}
	st := &engineState{}
	for _, x := range f.Facts {
		st.see(x)
	}
	return f.Life, f.Seq, st, nil
}

// follow reads the event stream from seq until the mind is back (nil,
// false), the stream lets go of seq (true: read the facts whole again), or
// it fails.
func (e *Easy) follow(ctx context.Context, life string, seq int64, st *engineState, code string) (bool, error) {
	r, err := e.req(ctx, "GET", fmt.Sprintf("/engine/v1/events?life=%s&since=%d", url.QueryEscape(life), seq), nil)
	if err != nil {
		return false, err
	}
	resp, err := e.Client.Do(r)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		return true, nil // another life, or a seq it no longer holds
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("%w: the events answered %d", ErrNothingToWaitOn, resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var ev engineEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.Gap {
			return true, nil
		}
		if st.back(code, st.see(ev)) {
			return false, nil
		}
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return false, fmt.Errorf("%w: the event stream ended", ErrNothingToWaitOn)
}
