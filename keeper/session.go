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
	Reasoning  string            `json:"reasoning,omitempty"`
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

// SessionMeta holds resumable session metadata persisted alongside tree.jsonl
// in meta.json so /sessions and /resume can list and restore past sessions.
type SessionMeta struct {
	Name              string    `json:"name"`
	Dir               string    `json:"dir,omitempty"`
	Title             string    `json:"title,omitempty"`
	ActiveBranch      string    `json:"active_branch,omitempty"`
	Model             string    `json:"model,omitempty"`
	Frame             string    `json:"frame,omitempty"`
	NodeCount         int       `json:"node_count"`
	LastPromptPreview string    `json:"last_prompt_preview,omitempty"`
	UpdatedAt         time.Time `json:"updated_at"`
}

const (
	sessionTreePlainFile  = "tree.jsonl"
	sessionTreeSealedFile = "tree.lines.sealed"
)

// SessionStore persists a branching conversation tree (tree.jsonl or
// tree.lines.sealed when Seal is configured), resumable metadata (meta.json),
// and reversible per-edit file checkpoints (checkpoints/*.json) on disk.
type SessionStore struct {
	mu      sync.Mutex
	dir     string
	seal    LineSeal
	nodes   map[string]*TreeNode
	order   []string
	heads   map[string]string // branch -> head node ID
	branch  string
	seq     int
	backups []FileBackup
	meta    SessionMeta
}

// OpenSessionStore opens or creates a branching session store in dir.
func OpenSessionStore(dir string) (*SessionStore, error) {
	return OpenSessionStoreWithSeal(dir, nil)
}

// OpenSessionStoreWithSeal opens or creates a branching session store in dir.
// When seal is non-nil, tree nodes are stored sealed in tree.lines.sealed and
// any legacy plaintext tree.jsonl is migrated once and removed.
func OpenSessionStoreWithSeal(dir string, seal LineSeal) (*SessionStore, error) {
	if err := os.MkdirAll(filepath.Join(dir, "checkpoints"), 0o700); err != nil {
		return nil, err
	}
	if seal != nil {
		if err := migratePlainLines(dir, sessionTreePlainFile, sessionTreeSealedFile, seal); err != nil {
			return nil, err
		}
	}
	s := &SessionStore{
		dir:    dir,
		seal:   seal,
		nodes:  map[string]*TreeNode{},
		heads:  map[string]string{"main": ""},
		branch: "main",
		meta: SessionMeta{
			Name: filepath.Base(dir),
			Dir:  dir,
		},
	}
	if err := s.loadTree(); err != nil {
		return nil, err
	}
	s.loadMeta()
	if err := s.loadCheckpoints(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *SessionStore) treePath() string {
	if s.seal != nil {
		return filepath.Join(s.dir, sessionTreeSealedFile)
	}
	return filepath.Join(s.dir, sessionTreePlainFile)
}
func (s *SessionStore) metaPath() string { return filepath.Join(s.dir, "meta.json") }

func (s *SessionStore) loadMeta() {
	raw, err := os.ReadFile(s.metaPath())
	if err != nil {
		return
	}
	var m SessionMeta
	if json.Unmarshal(raw, &m) == nil {
		if m.Name == "" {
			m.Name = filepath.Base(s.dir)
		}
		m.Dir = s.dir
		s.meta = m
		if m.ActiveBranch != "" {
			if _, ok := s.heads[m.ActiveBranch]; ok {
				s.branch = m.ActiveBranch
			}
		}
	}
}

func (s *SessionStore) writeMetaLocked() {
	s.meta.Name = filepath.Base(s.dir)
	s.meta.Dir = s.dir
	s.meta.ActiveBranch = s.branch
	s.meta.NodeCount = len(s.order)
	if s.meta.UpdatedAt.IsZero() {
		s.meta.UpdatedAt = time.Now().UTC()
	}
	b, err := json.MarshalIndent(s.meta, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(s.metaPath(), b, 0o600)
}

// Meta returns a snapshot of the session's resumable metadata.
func (s *SessionStore) Meta() SessionMeta {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.meta
	m.Name = filepath.Base(s.dir)
	m.Dir = s.dir
	m.ActiveBranch = s.branch
	m.NodeCount = len(s.order)
	return m
}

// UpdateMeta updates persisted session settings (title, model, frame) for /resume.
func (s *SessionStore) UpdateMeta(title, model, frame string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if title != "" {
		s.meta.Title = title
	}
	if model != "" {
		s.meta.Model = model
	}
	if frame != "" {
		s.meta.Frame = frame
	}
	s.meta.UpdatedAt = time.Now().UTC()
	s.writeMetaLocked()
}

// ListSessions scans rootDir for stored beeKeeper sessions and returns them
// sorted most-recently-updated first.
func ListSessions(rootDir string) ([]SessionMeta, error) {
	entries, err := os.ReadDir(rootDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []SessionMeta
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(rootDir, e.Name())
		treeInfo, terr := os.Stat(filepath.Join(dir, sessionTreeSealedFile))
		if terr != nil {
			treeInfo, terr = os.Stat(filepath.Join(dir, sessionTreePlainFile))
		}
		metaRaw, merr := os.ReadFile(filepath.Join(dir, "meta.json"))
		if terr != nil && merr != nil {
			continue
		}
		m := SessionMeta{Name: e.Name(), Dir: dir}
		if merr == nil {
			_ = json.Unmarshal(metaRaw, &m)
			m.Name = e.Name()
			m.Dir = dir
		}
		if m.UpdatedAt.IsZero() && treeInfo != nil {
			m.UpdatedAt = treeInfo.ModTime().UTC()
		}
		if m.NodeCount == 0 && terr == nil {
			if st, err := OpenSessionStore(dir); err == nil {
				m = st.Meta()
				if m.UpdatedAt.IsZero() {
					m.UpdatedAt = treeInfo.ModTime().UTC()
				}
			}
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// LatestSession returns the name of the most recently updated session in rootDir.
func LatestSession(rootDir string) (string, error) {
	list, err := ListSessions(rootDir)
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", errors.New("no saved sessions found")
	}
	return list[0].Name, nil
}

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
		raw := []byte(strings.TrimSpace(sc.Text()))
		if len(raw) == 0 {
			continue
		}
		if s.seal != nil {
			var err error
			raw, err = s.seal.Unseal(raw)
			if err != nil {
				continue
			}
		}
		var n TreeNode
		if json.Unmarshal(raw, &n) != nil || n.ID == "" {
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
	if s.seal != nil {
		b, err = s.seal.Seal(b)
		if err != nil {
			return TreeNode{}, fmt.Errorf("seal session node: %w", err)
		}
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
	if n.Role == "user" && n.Content != "" {
		s.meta.LastPromptPreview = firstLineClip(n.Content, 100)
	}
	if n.Model != "" {
		s.meta.Model = n.Model
	}
	s.meta.UpdatedAt = n.At
	s.writeMetaLocked()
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

// RewindTo moves the current branch's head back to exact ancestor nodeID
// (or "" to rewind to the empty root), returning the number of nodes dropped.
// Unlike Rewind(userTurns), this operates at node granularity so internal
// harness recovery never erases unrelated prior user turns.
func (s *SessionStore) RewindTo(nodeID string) (dropped int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.heads[s.branch]
	if cur == nodeID {
		return 0, nil
	}
	steps := 0
	walk := cur
	found := nodeID == ""
	for walk != "" {
		if walk == nodeID {
			found = true
			break
		}
		n := s.nodes[walk]
		if n == nil {
			break
		}
		steps++
		walk = n.ParentID
	}
	if !found {
		return 0, fmt.Errorf("node %q is not an ancestor of branch %q head %q", nodeID, s.branch, cur)
	}
	s.heads[s.branch] = nodeID
	return steps, nil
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
			msgs = append(msgs, engine.Message{
				Role:             "assistant",
				Content:          n.Content,
				ReasoningContent: n.Reasoning,
				ToolCalls:        n.ToolCalls,
			})
		case "tool":
			msgs = append(msgs, engine.Message{Role: "tool", Content: n.Content, ToolCallID: n.ToolCallID, Name: n.ToolName})
		}
	}
	return msgs
}

const (
	openingAnchorHeader = "## The Ask (verbatim — preserved across compaction)"
	openingAnchorStart  = "<the_ask>"
	openingAnchorEnd    = "</the_ask>"
)

func stripOpeningAnchorBlock(summary string) string {
	for {
		start := strings.Index(summary, openingAnchorHeader)
		if start < 0 {
			break
		}
		endRel := strings.Index(summary[start:], openingAnchorEnd)
		if endRel < 0 {
			break
		}
		end := start + endRel + len(openingAnchorEnd)
		for end < len(summary) && (summary[end] == '\n' || summary[end] == '\r') {
			end++
		}
		summary = strings.TrimSpace(summary[:start] + summary[end:])
	}
	return summary
}

// RootUserMessages walks the active branch all the way back to the true root
// (past any intermediate compact nodes) and returns all real user messages
// (skipping empty strings and synthetic harness nudges starting with "[")
// in chronological order.
func (s *SessionStore) RootUserMessages() []TreeNode {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	var rev []TreeNode
	cur := s.heads[s.branch]
	for cur != "" {
		n := s.nodes[cur]
		if n == nil {
			break
		}
		rev = append(rev, *n)
		cur = n.ParentID
	}
	s.mu.Unlock()

	var out []TreeNode
	for i := len(rev) - 1; i >= 0; i-- {
		n := rev[i]
		if n.Role != "user" {
			continue
		}
		txt := strings.TrimSpace(n.Content)
		if txt == "" || strings.HasPrefix(txt, "[") {
			continue
		}
		out = append(out, n)
	}
	return out
}

// SelectAskIndicesHeuristic identifies the user message containing the initial
// task/ask plus substantive follow-up requirement/scope messages when no LLM
// satellite is available to classify indices.
func SelectAskIndicesHeuristic(msgs []TreeNode, maxCount int) []int {
	if len(msgs) == 0 {
		return nil
	}
	if len(msgs) == 1 {
		return []int{0}
	}
	if maxCount <= 0 {
		maxCount = 4
	}
	isSubstantiveAsk := func(raw string) bool {
		t := strings.TrimSpace(raw)
		if len(t) >= 40 {
			return true
		}
		low := strings.ToLower(t)
		// Short messages with concrete action/constraint language still count as an ask.
		for _, cue := range []string{
			"fix ", "add ", "build ", "create ", "implement ", "refactor ", "make ",
			"update ", "change ", "remove ", "delete ", "cap ", "limit ", "use ",
			"don't ", "do not ", "never ", "always ", "also ", "instead ", "only ",
			"keep ", "switch ", "test ", "run ", "check ", "port ", "merge ",
			"/", "```", ".go", ".py", ".ts", ".js", ".md",
		} {
			if strings.Contains(low, cue) && len(t) >= 14 {
				return true
			}
		}
		return false
	}

	var picked []int
	for i, m := range msgs {
		if isSubstantiveAsk(m.Content) {
			picked = append(picked, i)
			if len(picked) >= maxCount {
				break
			}
		}
	}
	if len(picked) == 0 {
		return []int{0}
	}
	return picked
}

// FormatVerbatimAskBlock formats the selected user messages verbatim (never
// paraphrased or telephoned) into a delimited block pinned at the top of
// compacted summaries.
func FormatVerbatimAskBlock(msgs []TreeNode, indices []int, maxChars int) string {
	if len(msgs) == 0 || len(indices) == 0 {
		return ""
	}
	if maxChars <= 0 {
		maxChars = 2200
	}
	seen := map[int]bool{}
	var valid []int
	for _, idx := range indices {
		if idx >= 0 && idx < len(msgs) && !seen[idx] {
			seen[idx] = true
			valid = append(valid, idx)
		}
	}
	if len(valid) == 0 {
		return ""
	}
	sort.Ints(valid)

	var parts []string
	used := 0
	for _, idx := range valid {
		txt := strings.TrimSpace(msgs[idx].Content)
		if txt == "" {
			continue
		}
		rem := maxChars - used
		if rem <= 40 {
			break
		}
		if len(txt) > rem {
			txt = clipString(txt, rem)
		}
		parts = append(parts, txt)
		used += len(txt)
	}
	if len(parts) == 0 {
		return ""
	}
	return openingAnchorHeader + "\n" + openingAnchorStart + "\n" + strings.Join(parts, "\n---\n") + "\n" + openingAnchorEnd
}

// VerbatimOpeningBlock returns the verbatim "The Ask" block from root user
// messages using the heuristic selector (pass explicit indices to
// VerbatimAskBlock when identified by a satellite LLM).
func (s *SessionStore) VerbatimOpeningBlock(maxMessages, maxChars int) string {
	msgs := s.RootUserMessages()
	return FormatVerbatimAskBlock(msgs, SelectAskIndicesHeuristic(msgs, maxMessages), maxChars)
}

// CompactWithSummaryAndAsk appends a compacted summary while pinning the
// identified user "ask" messages verbatim directly from the true branch root
// (stripping any previously echoed anchor so repeated compactions never
// telephone or duplicate the ask). If askIndices is empty, falls back to
// SelectAskIndicesHeuristic.
func (s *SessionStore) CompactWithSummaryAndAsk(summary string, askIndices []int) string {
	summary = strings.TrimSpace(stripOpeningAnchorBlock(summary))
	if summary == "" {
		return ""
	}
	userMsgs := s.RootUserMessages()
	if len(askIndices) == 0 {
		askIndices = SelectAskIndicesHeuristic(userMsgs, 4)
	}
	anchor := FormatVerbatimAskBlock(userMsgs, askIndices, 2200)
	if anchor != "" {
		summary = anchor + "\n\n" + summary
	}
	summary = clipString(summary, 9600)
	_, _ = s.Append(TreeNode{Role: "compact", Content: summary})
	return summary
}

// CompactWithSummary appends an externally produced (e.g. cross-frame GPU
// compacted) summary as a compact node on the active branch, pinning the
// identified ask messages verbatim at the top.
func (s *SessionStore) CompactWithSummary(summary string) string {
	return s.CompactWithSummaryAndAsk(summary, nil)
}

// Compact summarizes older nodes on the active branch into a single compact
// node, leaving Band-1 prefixes untouched while preserving both the earliest
// goal context and the newest turns verbatim. Returns "" when fewer than 6
// nodes exist since the last compaction.
func (s *SessionStore) Compact() string {
	path := s.Path()
	if len(path) < 6 {
		return ""
	}
	const keepTail = 6
	tailStart := len(path) - keepTail
	if tailStart < 1 {
		tailStart = len(path)
	}
	var b strings.Builder
	b.WriteString("Earlier turns in this session:\n")
	for _, n := range path[:tailStart] {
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
	head := clipString(b.String(), 3200)
	tail := ""
	if tailStart < len(path) {
		tail = formatRecentTailForCompaction(path[tailStart:], 2800)
	}
	summary := combineSummaryAndTail(head, tail)
	return s.CompactWithSummary(summary)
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

// Dir returns the on-disk directory backing this session store.
func (s *SessionStore) Dir() string {
	return s.dir
}
