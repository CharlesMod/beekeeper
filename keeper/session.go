package keeper

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
)

// TreeNode is one node in a session's branching conversation tree (tree.jsonl).
// Every turn appends a node with a ParentID, enabling zero-copy /fork and /rewind
// without losing history or corrupting earlier branches.
type TreeNode struct {
	ID         string            `json:"id"`
	ParentID   string            `json:"parent_id,omitempty"`
	Branch     string            `json:"branch"`
	Role       string            `json:"role"` // "user", "assistant", "tool", "compact"
	Content    string            `json:"content,omitempty"`
	ToolCalls  []engine.ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
	ToolName   string            `json:"tool_name,omitempty"`
	Model      string            `json:"model,omitempty"`
	At         time.Time         `json:"at"`
}

// FileBackup stores the exact pre-edit snapshot of one file for /undo.
type FileBackup struct {
	ID      string    `json:"id"`
	Path    string    `json:"path"` // workspace-relative
	Existed bool      `json:"existed"`
	Content string    `json:"content,omitempty"`
	Mode    uint32    `json:"mode,omitempty"`
	At      time.Time `json:"at"`
}

// PathResolver resolves a stored relative checkpoint path back to a safe
// absolute workspace path (refusing traversal outside the workspace root).
type PathResolver func(relPath string) (absPath, cleanRel string, err error)

// SessionStore persists a branching conversation tree (tree.jsonl) and
// reversible per-edit file checkpoints (checkpoints/*.json) on disk.
type SessionStore struct {
	mu      sync.Mutex
	dir     string
	nodes   map[string]*TreeNode
	order   []string
	heads   map[string]string // branch -> head node ID
	branch  string
	seq     int
	backups []FileBackup
}

// OpenSessionStore opens or creates a branching session store in dir.
func OpenSessionStore(dir string) (*SessionStore, error) {
	if err := os.MkdirAll(filepath.Join(dir, "checkpoints"), 0o700); err != nil {
		return nil, err
	}
	s := &SessionStore{
		dir:    dir,
		nodes:  map[string]*TreeNode{},
		heads:  map[string]string{"main": ""},
		branch: "main",
	}
	if err := s.loadTree(); err != nil {
		return nil, err
	}
	if err := s.loadCheckpoints(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *SessionStore) treePath() string { return filepath.Join(s.dir, "tree.jsonl") }

func (s *SessionStore) loadTree() error {
	f, err := os.Open(s.treePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var n TreeNode
		if json.Unmarshal([]byte(line), &n) != nil || n.ID == "" {
			continue
		}
		cp := n
		s.nodes[n.ID] = &cp
		s.order = append(s.order, n.ID)
		if n.Branch != "" {
			s.heads[n.Branch] = n.ID
			s.branch = n.Branch
		}
		s.seq++
	}
	return sc.Err()
}

func (s *SessionStore) loadCheckpoints() error {
	entries, err := os.ReadDir(filepath.Join(s.dir, "checkpoints"))
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(s.dir, "checkpoints", name))
		if err != nil {
			continue
		}
		var fb FileBackup
		if json.Unmarshal(raw, &fb) == nil && fb.ID != "" {
			s.backups = append(s.backups, fb)
		}
	}
	return nil
}

// Append adds a node onto the current branch and flushes it to tree.jsonl.
func (s *SessionStore) Append(n TreeNode) (TreeNode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	if n.ID == "" {
		n.ID = fmt.Sprintf("n%04d", s.seq)
	}
	if n.Branch == "" {
		n.Branch = s.branch
	}
	if n.ParentID == "" {
		n.ParentID = s.heads[s.branch]
	}
	if n.At.IsZero() {
		n.At = time.Now().UTC()
	}
	b, err := json.Marshal(n)
	if err != nil {
		return TreeNode{}, err
	}
	f, err := os.OpenFile(s.treePath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return TreeNode{}, err
	}
	_, werr := f.Write(append(b, '\n'))
	cerr := f.Close()
	if werr != nil {
		return TreeNode{}, werr
	}
	if cerr != nil {
		return TreeNode{}, cerr
	}
	cp := n
	s.nodes[n.ID] = &cp
	s.order = append(s.order, n.ID)
	s.heads[s.branch] = n.ID
	return n, nil
}

// Branch returns the active branch name and head node ID.
func (s *SessionStore) Branch() (name, head string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.branch, s.heads[s.branch]
}

// Fork creates a new branch pointing at the current head and switches to it.
func (s *SessionStore) Fork(name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name = strings.TrimSpace(name)
	if name == "" {
		name = fmt.Sprintf("branch-%d", len(s.heads)+1)
	}
	if _, exists := s.heads[name]; exists {
		return "", fmt.Errorf("branch %q already exists", name)
	}
	head := s.heads[s.branch]
	s.heads[name] = head
	s.branch = name
	return name, nil
}

// Switch switches the active branch to an existing branch name.
func (s *SessionStore) Switch(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.heads[name]; !ok {
		return fmt.Errorf("unknown branch %q", name)
	}
	s.branch = name
	return nil
}

// Branches returns sorted branch names with their head IDs.
func (s *SessionStore) Branches() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.heads))
	for k := range s.heads {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, k := range names {
		mark := "  "
		if k == s.branch {
			mark = "* "
		}
		head := s.heads[k]
		if head == "" {
			head = "(empty)"
		}
		out = append(out, fmt.Sprintf("%s%s (%s)", mark, k, head))
	}
	return out
}

// Rewind moves the current branch's head backward by n user turns (default 1),
// preserving all history nodes in tree.jsonl.
func (s *SessionStore) Rewind(userTurns int) (newHead string, dropped int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if userTurns <= 0 {
		userTurns = 1
	}
	cur := s.heads[s.branch]
	if cur == "" {
		return "", 0, errors.New("nothing to rewind")
	}
	seenUsers := 0
	for cur != "" && seenUsers < userTurns {
		n := s.nodes[cur]
		if n == nil {
			break
		}
		dropped++
		if n.Role == "user" {
			seenUsers++
		}
		cur = n.ParentID
	}
	s.heads[s.branch] = cur
	return cur, dropped, nil
}

// Path returns the linear node sequence from root (or last compact node) to HEAD.
func (s *SessionStore) Path() []TreeNode {
	s.mu.Lock()
	defer s.mu.Unlock()
	var rev []TreeNode
	cur := s.heads[s.branch]
	for cur != "" {
		n := s.nodes[cur]
		if n == nil {
			break
		}
		rev = append(rev, *n)
		if n.Role == "compact" {
			break // compact node summarizes everything before it
		}
		cur = n.ParentID
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// Messages converts the active branch path into Band-2 engine.Messages ready for Chat.
func (s *SessionStore) Messages() []engine.Message {
	path := s.Path()
	msgs := make([]engine.Message, 0, len(path))
	for _, n := range path {
		switch n.Role {
		case "compact":
			msgs = append(msgs, engine.Message{
				Role:    "user",
				Content: "[Session Summary — earlier turns compacted]\n" + n.Content,
			})
		case "user":
			msgs = append(msgs, engine.Message{Role: "user", Content: n.Content})
		case "assistant":
			msgs = append(msgs, engine.Message{Role: "assistant", Content: n.Content, ToolCalls: n.ToolCalls})
		case "tool":
			msgs = append(msgs, engine.Message{Role: "tool", Content: n.Content, ToolCallID: n.ToolCallID, Name: n.ToolName})
		}
	}
	return msgs
}

// Compact summarizes older nodes on the active branch into a single compact
// node, leaving Band-1 prefixes untouched. Returns "" when fewer than 6 nodes
// exist since the last compaction.
func (s *SessionStore) Compact() string {
	path := s.Path()
	if len(path) < 6 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Earlier turns in this session:\n")
	for _, n := range path {
		switch n.Role {
		case "user":
			fmt.Fprintf(&b, "- User: %s\n", firstLineClip(n.Content, 160))
		case "assistant":
			if n.Content != "" {
				fmt.Fprintf(&b, "- Assistant: %s\n", firstLineClip(n.Content, 160))
			}
			for _, tc := range n.ToolCalls {
				fmt.Fprintf(&b, "  * called %s(%s)\n", tc.Function.Name, firstLineClip(tc.Function.Arguments, 80))
			}
		case "tool":
			fmt.Fprintf(&b, "  * %s -> %s\n", n.ToolName, firstLineClip(n.Content, 120))
		case "compact":
			b.WriteString(n.Content)
			b.WriteByte('\n')
		}
	}
	summary := clipString(b.String(), 6000)
	_, _ = s.Append(TreeNode{Role: "compact", Content: summary})
	return summary
}

// SaveCheckpoint snapshots a file before mutating it so Undo can revert cleanly.
func (s *SessionStore) SaveCheckpoint(absPath, relPath string) (FileBackup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fb := FileBackup{
		ID:   fmt.Sprintf("%06d", len(s.backups)+1),
		Path: relPath,
		At:   time.Now().UTC(),
	}
	if fi, err := os.Stat(absPath); err == nil {
		raw, rerr := os.ReadFile(absPath)
		if rerr != nil {
			return FileBackup{}, rerr
		}
		fb.Existed = true
		fb.Content = string(raw)
		fb.Mode = uint32(fi.Mode().Perm())
	}
	b, _ := json.Marshal(fb)
	cpFile := filepath.Join(s.dir, "checkpoints", fb.ID+".json")
	if err := os.WriteFile(cpFile, b, 0o600); err != nil {
		return FileBackup{}, err
	}
	s.backups = append(s.backups, fb)
	return fb, nil
}

// Undo reverts the last n file mutations in reverse order using resolve to
// map each workspace-relative path back to a safe absolute path.
func (s *SessionStore) Undo(resolve PathResolver, n int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n <= 0 {
		n = 1
	}
	if len(s.backups) == 0 {
		return nil, errors.New("no file edits to undo")
	}
	if resolve == nil {
		return nil, errors.New("path resolver is required for undo")
	}
	if n > len(s.backups) {
		n = len(s.backups)
	}
	var undone []string
	for i := 0; i < n; i++ {
		last := s.backups[len(s.backups)-1]
		s.backups = s.backups[:len(s.backups)-1]
		abs, _, err := resolve(last.Path)
		if err != nil {
			return undone, err
		}
		if last.Existed {
			mode := os.FileMode(last.Mode)
			if mode == 0 {
				mode = 0o644
			}
			if err := os.WriteFile(abs, []byte(last.Content), mode); err != nil {
				return undone, err
			}
			undone = append(undone, "restored "+last.Path)
		} else {
			if err := os.Remove(abs); err != nil && !errors.Is(err, os.ErrNotExist) {
				return undone, err
			}
			undone = append(undone, "removed "+last.Path)
		}
		_ = os.Remove(filepath.Join(s.dir, "checkpoints", last.ID+".json"))
	}
	return undone, nil
}

// CheckpointCount returns how many file edits can currently be undone.
func (s *SessionStore) CheckpointCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.backups)
}
