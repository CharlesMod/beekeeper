package keeper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Supported Subscription kinds.
const (
	SubFileCreated = "file.created"
	SubFileChanged = "file.changed"
	SubFileDeleted = "file.deleted"
	SubTimerAt     = "timer.at"
	SubTimerAfter  = "timer.after"
	SubTimerEvery  = "timer.every"
	SubHumReading  = "hum.reading"
)

// Subscription describes one event-driven trigger owned by a beeKeeper session.
// Code (OS kernel watches, single-shot timers, or Hive hum streams) monitors
// the condition and wakes the LLM only when it fires—zero polling.
type Subscription struct {
	ID          string         `json:"id"`
	Kind        string         `json:"kind"`
	Frame       string         `json:"frame,omitempty"`    // "" or "local" = this frame, or target Hive frame ("poe", "sprinter", etc.), or "*"
	Path        string         `json:"path,omitempty"`     // file or directory path for file.*
	At          time.Time      `json:"at,omitzero"`      // wall-clock target for timer.at
	After       time.Duration  `json:"after,omitempty"`  // relative delay for timer.after
	Every       time.Duration  `json:"every,omitempty"`  // repeat interval for timer.every
	Reading     string         `json:"reading,omitempty"`// hum reading name or prefix for hum.reading (e.g. "work.said", "forge.state")
	Key         string         `json:"key,omitempty"`    // optional hum reading key filter
	Match       string         `json:"match,omitempty"`  // optional case-insensitive substring match on reading payload
	Prompt      string         `json:"prompt"`           // instruction presented to the LLM when the event fires
	Once        bool           `json:"once"`             // auto-unsubscribe after firing once
	Cooldown    time.Duration  `json:"cooldown,omitempty"`
	Active      bool           `json:"active"`
	CreatedAt   time.Time      `json:"created_at"`
	FiredCount  int            `json:"fired_count,omitempty"`
	LastFiredAt time.Time      `json:"last_fired_at,omitzero"`
	Meta        map[string]any `json:"meta,omitempty"`
}

// FiredEvent is emitted when a Subscription triggers, carrying verified
// code-observed facts to wake and inform the LLM.
type FiredEvent struct {
	SubscriptionID string         `json:"subscription_id"`
	Kind           string         `json:"kind"`
	Frame          string         `json:"frame"`
	At             time.Time      `json:"at"`
	Summary        string         `json:"summary"`
	Detail         map[string]any `json:"detail,omitempty"`
	Prompt         string         `json:"prompt"`
}

// SubscriptionManager manages live event subscriptions and exposes a reactive
// channel of FiredEvent notifications that wake the agent without polling.
type SubscriptionManager interface {
	Subscribe(ctx context.Context, sub Subscription) (Subscription, error)
	Unsubscribe(ctx context.Context, id string) error
	List() []Subscription
	Events() <-chan FiredEvent
	Close() error
}

// WatchStop cancels an active underlying watch (OS kernel fd, remote hum level, etc.).
type WatchStop func()

// EventEmitFunc delivers one observed match from a watcher backend into the manager.
type EventEmitFunc func(summary string, detail map[string]any)

// WatchBackend installs an event-driven watch for a non-timer Subscription (such
// as OS inotify/kqueue file watches, remote Hive frame sub.want watches, or hum
// reading listeners) and returns a WatchStop handle that releases all resources.
type WatchBackend interface {
	StartWatch(ctx context.Context, sub Subscription, emit EventEmitFunc) (WatchStop, error)
}

// SubscriptionManagerConfig configures a LocalSubscriptionManager.
type SubscriptionManagerConfig struct {
	// LocalFrame is the display name for this machine (defaults to "local").
	LocalFrame string
	// StorePath optionally persists subscriptions atomically (0600 JSON).
	StorePath string
	// Backend installs file.* and hum.reading / remote-frame watches.
	// Timer subscriptions (timer.at, timer.after, timer.every) are handled natively.
	Backend WatchBackend
	// BufferSize sets the FiredEvent channel capacity (default 64).
	BufferSize int
	// Now optionally overrides time.Now for deterministic tests.
	Now func() time.Time
}

type activeSub struct {
	sub   Subscription
	timer *time.Timer
	stop  WatchStop
}

type subStoreSnapshot struct {
	Subscriptions []Subscription `json:"subscriptions"`
}

// LocalSubscriptionManager implements SubscriptionManager with native
// time.AfterFunc timers, optional atomic 0600 persistence, per-subscription
// cooldown gating, Once auto-cleanup, and pluggable OS/Hive WatchBackend.
// Safe for concurrent use.
type LocalSubscriptionManager struct {
	cfg    SubscriptionManagerConfig
	nowFn  func() time.Time
	events chan FiredEvent

	mu     sync.Mutex
	subs   map[string]*activeSub
	closed bool
	ctx    context.Context
	cancel context.CancelFunc
}

// NewLocalSubscriptionManager creates a LocalSubscriptionManager and reloads any
// persisted active subscriptions from cfg.StorePath.
func NewLocalSubscriptionManager(cfg SubscriptionManagerConfig) (*LocalSubscriptionManager, error) {
	if strings.TrimSpace(cfg.LocalFrame) == "" {
		cfg.LocalFrame = "local"
	}
	if cfg.BufferSize <= 0 {
		cfg.BufferSize = 64
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &LocalSubscriptionManager{
		cfg:    cfg,
		nowFn:  nowFn,
		events: make(chan FiredEvent, cfg.BufferSize),
		subs:   make(map[string]*activeSub),
		ctx:    ctx,
		cancel: cancel,
	}
	if strings.TrimSpace(cfg.StorePath) != "" {
		if err := m.loadPersisted(); err != nil {
			cancel()
			return nil, err
		}
	}
	return m, nil
}

// LocalFrame returns the configured name of this frame.
func (m *LocalSubscriptionManager) LocalFrame() string {
	return m.cfg.LocalFrame
}

// Events returns the read-only channel of fired events.
func (m *LocalSubscriptionManager) Events() <-chan FiredEvent {
	return m.events
}

// List returns all active subscriptions sorted by creation time, then ID.
func (m *LocalSubscriptionManager) List() []Subscription {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Subscription, 0, len(m.subs))
	for _, a := range m.subs {
		out = append(out, a.sub)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ValidateSubscription checks required fields and defaults on a Subscription.
func ValidateSubscription(sub *Subscription, localFrame string, now time.Time) error {
	sub.ID = strings.TrimSpace(sub.ID)
	sub.Kind = strings.ToLower(strings.TrimSpace(sub.Kind))
	sub.Frame = strings.TrimSpace(sub.Frame)
	sub.Path = strings.TrimSpace(sub.Path)
	sub.Reading = strings.TrimSpace(sub.Reading)
	sub.Key = strings.TrimSpace(sub.Key)
	sub.Match = strings.TrimSpace(sub.Match)
	sub.Prompt = strings.TrimSpace(sub.Prompt)

	if sub.Prompt == "" {
		return errors.New("subscription requires a non-empty prompt describing what to do when it fires")
	}
	if sub.Cooldown < 0 {
		return fmt.Errorf("subscription cooldown %s cannot be negative", sub.Cooldown)
	}
	if sub.Frame == "" || strings.EqualFold(sub.Frame, "local") {
		if sub.Kind == SubHumReading {
			sub.Frame = "*"
		} else {
			sub.Frame = localFrame
		}
	}

	switch sub.Kind {
	case SubFileCreated, SubFileChanged, SubFileDeleted:
		if sub.Path == "" {
			return fmt.Errorf("%s subscription requires path", sub.Kind)
		}
		if strings.ContainsRune(sub.Path, 0) {
			return errors.New("subscription path cannot contain NUL bytes")
		}
	case SubTimerAt:
		if sub.At.IsZero() {
			return errors.New("timer.at subscription requires a valid target time")
		}
		sub.Once = true
	case SubTimerAfter:
		if sub.After <= 0 {
			return errors.New("timer.after subscription requires a positive duration")
		}
		if sub.At.IsZero() {
			sub.At = now.Add(sub.After)
		}
		sub.Once = true
	case SubTimerEvery:
		if sub.Every < time.Second {
			return errors.New("timer.every subscription requires an interval of at least 1s")
		}
		sub.Once = false
	case SubHumReading:
		if sub.Reading == "" {
			return errors.New("hum.reading subscription requires reading name or prefix (e.g. work.said, forge.state)")
		}
	default:
		return fmt.Errorf("unsupported subscription kind %q (use file.created, file.changed, file.deleted, timer.at, timer.after, timer.every, or hum.reading)", sub.Kind)
	}
	return nil
}

// Subscribe validates, persists, and arms a new event subscription.
func (m *LocalSubscriptionManager) Subscribe(ctx context.Context, sub Subscription) (Subscription, error) {
	now := m.nowFn()
	if err := ValidateSubscription(&sub, m.cfg.LocalFrame, now); err != nil {
		return Subscription{}, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Subscription{}, errors.New("subscription manager is closed")
	}
	if sub.ID == "" {
		sub.ID = newSubID()
		for _, exists := m.subs[sub.ID]; exists; _, exists = m.subs[sub.ID] {
			sub.ID = newSubID()
		}
	} else if _, exists := m.subs[sub.ID]; exists {
		m.mu.Unlock()
		return Subscription{}, fmt.Errorf("subscription %q already exists", sub.ID)
	}
	if sub.CreatedAt.IsZero() {
		sub.CreatedAt = now
	}
	sub.Active = true

	act := &activeSub{sub: sub}
	m.subs[sub.ID] = act
	m.mu.Unlock()

	if err := m.arm(ctx, act); err != nil {
		m.mu.Lock()
		delete(m.subs, sub.ID)
		m.mu.Unlock()
		return Subscription{}, err
	}

	m.mu.Lock()
	_ = m.saveLocked()
	saved := act.sub
	m.mu.Unlock()
	return saved, nil
}

// Unsubscribe cancels and removes an active subscription (or all when id == "all").
func (m *LocalSubscriptionManager) Unsubscribe(_ context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("subscription id is required")
	}
	m.mu.Lock()
	if strings.EqualFold(id, "all") {
		stops := make([]*activeSub, 0, len(m.subs))
		for k, a := range m.subs {
			stops = append(stops, a)
			delete(m.subs, k)
		}
		_ = m.saveLocked()
		m.mu.Unlock()
		for _, a := range stops {
			stopActiveSub(a)
		}
		return nil
	}
	act, ok := m.subs[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("unknown subscription %q", id)
	}
	delete(m.subs, id)
	_ = m.saveLocked()
	m.mu.Unlock()
	stopActiveSub(act)
	return nil
}

// Close cancels all timers and active watches cleanly.
func (m *LocalSubscriptionManager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	stops := make([]*activeSub, 0, len(m.subs))
	for k, a := range m.subs {
		stops = append(stops, a)
		delete(m.subs, k)
	}
	m.mu.Unlock()

	m.cancel()
	for _, a := range stops {
		stopActiveSub(a)
	}
	return nil
}

func stopActiveSub(a *activeSub) {
	if a == nil {
		return
	}
	if a.timer != nil {
		a.timer.Stop()
	}
	if a.stop != nil {
		a.stop()
	}
}

func (m *LocalSubscriptionManager) arm(ctx context.Context, act *activeSub) error {
	sub := act.sub
	switch sub.Kind {
	case SubTimerAt, SubTimerAfter:
		delay := sub.At.Sub(m.nowFn())
		if delay < 0 {
			delay = 0
		}
		id := sub.ID
		targetAt := sub.At
		t := time.AfterFunc(delay, func() {
			summary := fmt.Sprintf("%s fired at %s", sub.Kind, m.nowFn().Format(time.RFC3339))
			m.fire(id, summary, map[string]any{
				"scheduled_at": targetAt.Format(time.RFC3339),
			})
		})
		m.mu.Lock()
		if cur, ok := m.subs[id]; ok && cur == act && !m.closed {
			act.timer = t
		} else {
			t.Stop()
		}
		m.mu.Unlock()
		return nil

	case SubTimerEvery:
		m.scheduleNextRepeat(act)
		return nil

	default:
		if m.cfg.Backend == nil {
			return fmt.Errorf("no watch backend configured for %s subscriptions", sub.Kind)
		}
		id := sub.ID
		watchCtx := m.ctx
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		stop, err := m.cfg.Backend.StartWatch(watchCtx, sub, func(summary string, detail map[string]any) {
			m.fire(id, summary, detail)
		})
		if err != nil {
			return err
		}
		m.mu.Lock()
		if cur, ok := m.subs[id]; ok && cur == act && !m.closed {
			act.stop = stop
		} else if stop != nil {
			m.mu.Unlock()
			stop()
			return nil
		}
		m.mu.Unlock()
		return nil
	}
}

func (m *LocalSubscriptionManager) scheduleNextRepeat(act *activeSub) {
	id := act.sub.ID
	every := act.sub.Every
	t := time.AfterFunc(every, func() {
		summary := fmt.Sprintf("timer.every (%s) fired at %s", every, m.nowFn().Format(time.RFC3339))
		m.fire(id, summary, map[string]any{
			"interval": every.String(),
		})
		m.mu.Lock()
		cur, ok := m.subs[id]
		closed := m.closed
		m.mu.Unlock()
		if ok && cur == act && !closed {
			m.scheduleNextRepeat(act)
		}
	})
	m.mu.Lock()
	if cur, ok := m.subs[id]; ok && cur == act && !m.closed {
		act.timer = t
	} else {
		t.Stop()
	}
	m.mu.Unlock()
}

func (m *LocalSubscriptionManager) fire(id, summary string, detail map[string]any) {
	now := m.nowFn()
	var (
		ev      FiredEvent
		toStop  *activeSub
		emitNow bool
	)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	act, ok := m.subs[id]
	if !ok || !act.sub.Active {
		m.mu.Unlock()
		return
	}
	if act.sub.Cooldown > 0 && !act.sub.LastFiredAt.IsZero() && now.Sub(act.sub.LastFiredAt) < act.sub.Cooldown {
		m.mu.Unlock()
		return
	}
	act.sub.FiredCount++
	act.sub.LastFiredAt = now

	if strings.TrimSpace(summary) == "" {
		summary = fmt.Sprintf("%s on %s", act.sub.Kind, act.sub.Frame)
	}
	ev = FiredEvent{
		SubscriptionID: act.sub.ID,
		Kind:           act.sub.Kind,
		Frame:          act.sub.Frame,
		At:             now,
		Summary:        summary,
		Detail:         detail,
		Prompt:         act.sub.Prompt,
	}
	if act.sub.Once {
		delete(m.subs, id)
		toStop = act
	}
	_ = m.saveLocked()
	emitNow = true
	m.mu.Unlock()

	if toStop != nil {
		stopActiveSub(toStop)
	}
	if emitNow {
		select {
		case m.events <- ev:
		default:
			// Drop oldest queued event if consumer fell behind, keeping newest.
			select {
			case <-m.events:
			default:
			}
			select {
			case m.events <- ev:
			default:
			}
		}
	}
}

func (m *LocalSubscriptionManager) loadPersisted() error {
	raw, err := os.ReadFile(m.cfg.StorePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read subscriptions %s: %w", m.cfg.StorePath, err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return nil
	}
	var snap subStoreSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return fmt.Errorf("parse subscriptions %s: %w", m.cfg.StorePath, err)
	}
	now := m.nowFn()
	for _, s := range snap.Subscriptions {
		if s.ID == "" || !s.Active {
			continue
		}
		// Skip expired one-shot timers that already passed while the process was stopped.
		if (s.Kind == SubTimerAt || s.Kind == SubTimerAfter) && !s.At.IsZero() && s.At.Before(now.Add(-5*time.Minute)) {
			continue
		}
		act := &activeSub{sub: s}
		m.mu.Lock()
		m.subs[s.ID] = act
		m.mu.Unlock()
		if err := m.arm(m.ctx, act); err != nil {
			m.mu.Lock()
			delete(m.subs, s.ID)
			m.mu.Unlock()
		}
	}
	return nil
}

func (m *LocalSubscriptionManager) saveLocked() error {
	if strings.TrimSpace(m.cfg.StorePath) == "" {
		return nil
	}
	list := make([]Subscription, 0, len(m.subs))
	for _, a := range m.subs {
		list = append(list, a.sub)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	b, err := json.MarshalIndent(subStoreSnapshot{Subscriptions: list}, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	dir := filepath.Dir(m.cfg.StorePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".subs-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, m.cfg.StorePath)
}

func newSubID() string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("sub-%x", time.Now().UnixNano()&0xffffffff)
	}
	return "sub-" + hex.EncodeToString(buf[:])
}

// FormatFiredEventPrompt builds the Band-3 user message presented to the LLM
// when an event wakes the harness. Keeps Band 1 untouched for KV-cache hits.
func FormatFiredEventPrompt(ev FiredEvent) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[HIVE EVENT %s]\n", ev.SubscriptionID)
	fmt.Fprintf(&b, "Kind: %s\n", ev.Kind)
	if ev.Frame != "" {
		fmt.Fprintf(&b, "Frame: %s\n", ev.Frame)
	}
	if !ev.At.IsZero() {
		fmt.Fprintf(&b, "Fired at: %s\n", ev.At.Format(time.RFC3339))
	}
	if ev.Summary != "" {
		fmt.Fprintf(&b, "Observed: %s\n", ev.Summary)
	}
	if len(ev.Detail) > 0 {
		keys := make([]string, 0, len(ev.Detail))
		for k := range ev.Detail {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteString("Details:\n")
		for _, k := range keys {
			v := ev.Detail[k]
			switch x := v.(type) {
			case string:
				fmt.Fprintf(&b, "  %s: %s\n", k, x)
			default:
				if raw, err := json.Marshal(x); err == nil {
					fmt.Fprintf(&b, "  %s: %s\n", k, string(raw))
				}
			}
		}
	}
	fmt.Fprintf(&b, "\nInstruction when fired:\n%s\n", ev.Prompt)
	return b.String()
}
