package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Easy is a client of easyEngine (or, failing an attach route, of a plain
// llama-server, whose served n_ctx is then the share). It speaks the
// engine's attach, its proxy's chat route, and its refusals.
type Easy struct {
	Base   string // e.g. http://127.0.0.1:47480
	Token  string // a bearer token, for a non-loopback engine
	Client *http.Client

	mu    sync.Mutex
	share Share
	name  string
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
	e.mu.Unlock()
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
	if e.name != "" {
		r.Header.Set("X-Easy-Client", e.name)
	}
	if e.Token != "" {
		r.Header.Set("Authorization", "Bearer "+e.Token)
	}
	return r, nil
}

type attachView struct {
	Status string `json:"status"`
	End    string `json:"end"`
	Slots  struct {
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

// Attach asks for a share with hold: true and keeps reading the held answer,
// so Share always says the newest share. The hold lasts as long as ctx.
func (e *Easy) Attach(ctx context.Context, p Profile) (Share, error) {
	e.name = p.Name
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
	e.setShare(v.share())
	go func() {
		defer resp.Body.Close()
		for sc.Scan() {
			var n attachView
			if json.Unmarshal(sc.Bytes(), &n) != nil {
				continue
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
	var p struct {
		NCtx int `json:"n_ctx"`
		Gen  struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
		Model string `json:"model_path"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&p); err != nil {
		return Share{}, fmt.Errorf("no attach route and no /props: %w", err)
	}
	n := p.Gen.NCtx
	if n == 0 {
		n = p.NCtx
	}
	s := Share{Slots: 1, Context: n, Model: p.Model, Usable: true, Why: "a plain model server: its served n_ctx"}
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
	body := map[string]any{"messages": q.Messages, "stream": true, "cache_prompt": true, "id_slot": q.Slot,
		"stream_options": map[string]any{"include_usage": true}}
	if len(q.Tools) > 0 {
		body["tools"] = q.Tools
	}
	if q.ToolChoice != "" && len(q.Tools) > 0 {
		body["tool_choice"] = q.ToolChoice
	}
	if q.MaxTokens > 0 {
		body["max_tokens"] = q.MaxTokens
	}
	if len(q.JSONSchema) > 0 {
		body["json_schema"] = q.JSONSchema
	}
	r, err := e.req(ctx, "POST", "/v1/chat/completions", body)
	if err != nil {
		return Reply{}, err
	}
	if q.Sampler != "" {
		r.Header.Set("X-Easy-Sampler", q.Sampler)
	}
	start := time.Now()
	resp, err := e.Client.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return Reply{Finish: "stopped", Numbers: Numbers{Cached: -1, Took: time.Since(start)}}, nil
		}
		return Reply{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Reply{}, refusal(resp)
	}
	rep := Reply{Numbers: Numbers{Cached: -1}}
	calls := map[int]*ToolCall{}
	var content, reasoning strings.Builder
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var ch chunk
		if json.Unmarshal([]byte(data), &ch) != nil {
			continue
		}
		for _, c := range ch.Choices {
			if c.Delta.Content != "" {
				content.WriteString(c.Delta.Content)
				if onDelta != nil {
					onDelta(c.Delta.Content)
				}
			}
			reasoning.WriteString(c.Delta.Reasoning)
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
			}
			if c.Finish != "" {
				rep.Finish = c.Finish
			}
		}
		if ch.Timings != nil {
			rep.Numbers.Prompt = ch.Timings.PromptN + ch.Timings.CacheN
			rep.Numbers.Cached = ch.Timings.CacheN
			rep.Numbers.Completion = ch.Timings.PredictedN
		} else if ch.Usage != nil && rep.Numbers.Prompt == 0 {
			rep.Numbers.Prompt = ch.Usage.Prompt
			rep.Numbers.Completion = ch.Usage.Completion
			if ch.Usage.Details != nil {
				rep.Numbers.Cached = ch.Usage.Details.Cached
			}
		}
	}
	rep.Content, rep.Reasoning = content.String(), reasoning.String()
	for i := 0; i < len(calls); i++ {
		if t := calls[i]; t != nil {
			rep.ToolCalls = append(rep.ToolCalls, *t)
		}
	}
	rep.Numbers.Took = time.Since(start)
	if ctx.Err() != nil {
		rep.Finish = "stopped"
		return rep, nil
	}
	if err := sc.Err(); err != nil && !errors.Is(err, context.Canceled) {
		return rep, err
	}
	return rep, nil
}

type chunk struct {
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			Reasoning string `json:"reasoning_content"`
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
		PromptN    int `json:"prompt_n"`
		CacheN     int `json:"cache_n"`
		PredictedN int `json:"predicted_n"`
	} `json:"timings"`
	Usage *struct {
		Prompt     int `json:"prompt_tokens"`
		Completion int `json:"completion_tokens"`
		Details    *struct {
			Cached int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}
