package keeper

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/CharlesMod/beekeeper/engine"
)

const (
	TodoStatusPending    = "pending"
	TodoStatusInProgress = "in_progress"
	TodoStatusCompleted  = "completed"
	TodoStatusCancelled  = "cancelled"

	maxTodoItems        = 256
	maxTodoContentChars = 2000
	maxTodoIDChars      = 64
	todosFileName       = "todos.json"

	todoCompactionHeader = "[ACTIVE SESSION TODOS — PRESERVE ACROSS COMPACTION]"
	todoCompactionFooter = "[/ACTIVE SESSION TODOS]"
)

// TodoItem represents one tracked task entry in a session's persistent checklist.
type TodoItem struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"` // "pending", "in_progress", "completed", "cancelled"
	Parent  string `json:"parent,omitempty"`
}

type todoFilePayload struct {
	Revision int        `json:"revision"`
	Items    []TodoItem `json:"items"`
}

// TodoStore persists and manages a thread-safe per-session todo checklist in
// <sessionDir>/todos.json so multi-step plans survive resume and compaction.
type TodoStore struct {
	mu       sync.RWMutex
	dir      string
	items    []TodoItem
	revision int
}

// NewTodoStore creates a TodoStore backed by <sessionDir>/todos.json (if
// sessionDir is non-empty) and loads any existing checklist non-fatally.
func NewTodoStore(sessionDir string) *TodoStore {
	ts := &TodoStore{
		dir: strings.TrimSpace(sessionDir),
	}
	ts.loadLocked()
	return ts
}

// SetDir switches the backing session directory and cleanly reloads todos.json.
func (ts *TodoStore) SetDir(sessionDir string) {
	if ts == nil {
		return
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.dir = strings.TrimSpace(sessionDir)
	ts.items = nil
	ts.revision = 0
	ts.loadLocked()
}

// List returns a defensive copy of all tracked todo items.
func (ts *TodoStore) List() []TodoItem {
	if ts == nil {
		return nil
	}
	ts.mu.RLock()
	defer ts.mu.RUnlock()
	if len(ts.items) == 0 {
		return nil
	}
	out := make([]TodoItem, len(ts.items))
	copy(out, ts.items)
	return out
}

// Write updates the session todo list and returns the updated slice plus how
// many items newly transitioned to "completed" in this call (used by the
// anti-mass-checkoff guard).
func (ts *TodoStore) Write(items []TodoItem, merge bool) ([]TodoItem, int, error) {
	if ts == nil {
		return nil, 0, errors.New("todo store is not initialized")
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()

	prevStatus := make(map[string]string, len(ts.items))
	for _, it := range ts.items {
		prevStatus[it.ID] = it.Status
	}

	var candidate []TodoItem
	idxByID := make(map[string]int)
	if merge {
		candidate = make([]TodoItem, len(ts.items))
		copy(candidate, ts.items)
		for i, it := range candidate {
			idxByID[it.ID] = i
		}
		nextAuto := len(candidate) + 1
		for _, in := range items {
			id := clipTodoUTF8(strings.TrimSpace(in.ID), maxTodoIDChars)
			if id != "" {
				if idx, exists := idxByID[id]; exists {
					if c := strings.TrimSpace(in.Content); c != "" {
						candidate[idx].Content = clipTodoUTF8(c, maxTodoContentChars)
					}
					if st, ok := validTodoStatus(in.Status); ok {
						candidate[idx].Status = st
					}
					if p := clipTodoUTF8(strings.TrimSpace(in.Parent), maxTodoIDChars); p != "" {
						candidate[idx].Parent = p
					}
					continue
				}
			}
			content := strings.TrimSpace(in.Content)
			if content == "" {
				return nil, 0, fmt.Errorf("todo item %q requires non-empty content", id)
			}
			content = clipTodoUTF8(content, maxTodoContentChars)
			if id == "" {
				id, nextAuto = nextUnusedTodoID(idxByID, nextAuto)
			}
			st, ok := validTodoStatus(in.Status)
			if !ok {
				st = TodoStatusPending
			}
			idxByID[id] = len(candidate)
			candidate = append(candidate, TodoItem{
				ID:      id,
				Content: content,
				Status:  st,
				Parent:  clipTodoUTF8(strings.TrimSpace(in.Parent), maxTodoIDChars),
			})
		}
	} else {
		nextAuto := 1
		for _, in := range items {
			content := strings.TrimSpace(in.Content)
			if content == "" {
				return nil, 0, fmt.Errorf("todo item %q requires non-empty content", strings.TrimSpace(in.ID))
			}
			content = clipTodoUTF8(content, maxTodoContentChars)
			id := clipTodoUTF8(strings.TrimSpace(in.ID), maxTodoIDChars)
			if id == "" {
				id, nextAuto = nextUnusedTodoID(idxByID, nextAuto)
			}
			if _, dup := idxByID[id]; dup {
				return nil, 0, fmt.Errorf("duplicate todo id %q", id)
			}
			st, ok := validTodoStatus(in.Status)
			if !ok {
				st = TodoStatusPending
			}
			idxByID[id] = len(candidate)
			candidate = append(candidate, TodoItem{
				ID:      id,
				Content: content,
				Status:  st,
				Parent:  clipTodoUTF8(strings.TrimSpace(in.Parent), maxTodoIDChars),
			})
		}
	}

	if len(candidate) > maxTodoItems {
		return nil, 0, fmt.Errorf("too many todo items (%d > max %d)", len(candidate), maxTodoItems)
	}
	newlyCompleted := 0
	for _, it := range candidate {
		if it.Status == TodoStatusCompleted && prevStatus[it.ID] != TodoStatusCompleted {
			newlyCompleted++
		}
	}

	nextRev := ts.revision + 1
	if err := ts.saveLocked(candidate, nextRev); err != nil {
		return nil, 0, err
	}
	ts.items = candidate
	ts.revision = nextRev

	out := make([]TodoItem, len(candidate))
	copy(out, candidate)
	return out, newlyCompleted, nil
}

// ActiveSummary returns a compact markdown block of active (in_progress +
// pending) todos, or "" if none are active.
func (ts *TodoStore) ActiveSummary(maxChars int) string {
	items := ts.List()
	if len(items) == 0 {
		return ""
	}
	var lines []string
	for _, it := range items {
		if it.Status != TodoStatusInProgress && it.Status != TodoStatusPending {
			continue
		}
		mark := "[ ]"
		if it.Status == TodoStatusInProgress {
			mark = "[~]"
		}
		lines = append(lines, fmt.Sprintf("- %s (%s) %s", mark, it.ID, it.Content))
	}
	if len(lines) == 0 {
		return ""
	}
	out := strings.Join(lines, "\n")
	if maxChars > 0 && len(out) > maxChars {
		out = clipString(out, maxChars)
	}
	return out
}

// CompactionBlock returns a fenced block preserving active todos across compaction.
func (ts *TodoStore) CompactionBlock() string {
	sum := ts.ActiveSummary(2000)
	if sum == "" {
		return ""
	}
	return todoCompactionHeader + "\n" + sum + "\n" + todoCompactionFooter
}

// TodoToolDef returns the standard native tool declaration for todo_list.
func TodoToolDef() engine.Tool {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"todos": map[string]any{
				"type":        "array",
				"description": "Omit or pass empty to read the current list. Pass items to create/update the checklist.",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":      map[string]any{"type": "string", "description": "Stable item ID (e.g. '1', '2')"},
						"content": map[string]any{"type": "string", "description": "Short imperative task description"},
						"status":  map[string]any{"type": "string", "enum": []string{TodoStatusPending, TodoStatusInProgress, TodoStatusCompleted, TodoStatusCancelled}},
						"parent":  map[string]any{"type": "string", "description": "Optional parent item ID"},
					},
					"required": []string{"content"},
				},
			},
			"merge": map[string]any{
				"type":        "boolean",
				"description": "When true (default), merge updates by ID; when false, replace the entire list.",
			},
		},
	}
	b, _ := json.Marshal(schema)
	var t engine.Tool
	t.Type = "function"
	t.Function.Name = "todo_list"
	t.Function.Description = "Maintain a live per-session task checklist (persisted across resume and compaction). Create the list upfront for 3+ step tasks, mark each item in_progress when starting it and completed immediately as soon as it finishes — avoid batch-checking multiple items at the end."
	t.Function.Parameters = b
	return t
}

// ExecTodoTool executes a todo_list tool call against ts and emits the live
// anti-mass-checkoff reminder whenever >=2 items are completed in one batch.
func ExecTodoTool(ts *TodoStore, rawArgs string) ToolResult {
	if ts == nil {
		return ToolResult{Output: "error: todo_list store is not configured"}
	}
	var payload struct {
		Todos []TodoItem `json:"todos"`
		Merge *bool      `json:"merge"`
	}
	if strings.TrimSpace(rawArgs) != "" {
		if err := json.Unmarshal([]byte(rawArgs), &payload); err != nil {
			return ToolResult{Output: "error: invalid todo_list arguments: " + err.Error()}
		}
	}
	if len(payload.Todos) == 0 && (payload.Merge == nil || *payload.Merge) {
		items := ts.List()
		return ToolResult{Output: formatTodoList(items, 0)}
	}
	merge := true
	if payload.Merge != nil {
		merge = *payload.Merge
	}
	items, newlyCompleted, err := ts.Write(payload.Todos, merge)
	if err != nil {
		return ToolResult{Output: "error: " + err.Error()}
	}
	return ToolResult{Output: formatTodoList(items, newlyCompleted)}
}

func formatTodoList(items []TodoItem, newlyCompleted int) string {
	if len(items) == 0 {
		return "todo_list: empty"
	}
	var b strings.Builder
	var pending, inProg, done, cancelled int
	for _, it := range items {
		mark := "[ ]"
		switch it.Status {
		case TodoStatusInProgress:
			mark = "[~]"
			inProg++
		case TodoStatusCompleted:
			mark = "[x]"
			done++
		case TodoStatusCancelled:
			mark = "[-]"
			cancelled++
		default:
			pending++
		}
		fmt.Fprintf(&b, "%s %s: %s\n", mark, it.ID, it.Content)
	}
	fmt.Fprintf(&b, "summary: %d total (%d in_progress, %d pending, %d completed", len(items), inProg, pending, done)
	if cancelled > 0 {
		fmt.Fprintf(&b, ", %d cancelled", cancelled)
	}
	b.WriteString(")")
	if newlyCompleted >= 2 {
		b.WriteString("\nnote: you marked multiple items completed in one batch — prefer marking each item completed right after it finishes so live progress stays visible.")
	}
	return b.String()
}

func (ts *TodoStore) filePath() string {
	if ts.dir == "" {
		return ""
	}
	return filepath.Join(ts.dir, todosFileName)
}

func (ts *TodoStore) loadLocked() {
	p := ts.filePath()
	if p == "" {
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return
	}
	var pl todoFilePayload
	if json.Unmarshal(raw, &pl) != nil {
		return
	}
	ts.items = pl.Items
	ts.revision = pl.Revision
}

func (ts *TodoStore) saveLocked(items []TodoItem, rev int) error {
	p := ts.filePath()
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(ts.dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(todoFilePayload{Revision: rev, Items: items}, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func validTodoStatus(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case TodoStatusPending:
		return TodoStatusPending, true
	case TodoStatusInProgress, "active", "doing":
		return TodoStatusInProgress, true
	case TodoStatusCompleted, "done":
		return TodoStatusCompleted, true
	case TodoStatusCancelled, "canceled", "skipped":
		return TodoStatusCancelled, true
	default:
		return "", false
	}
}

func nextUnusedTodoID(used map[string]int, start int) (string, int) {
	for n := start; ; n++ {
		id := fmt.Sprint(n)
		if _, exists := used[id]; !exists {
			return id, n + 1
		}
	}
}

func clipTodoUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes]
}
