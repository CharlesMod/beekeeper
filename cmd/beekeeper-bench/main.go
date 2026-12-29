// beekeeper-bench is a headless CLI driver for beeKeeper's unified keeper.Harness,
// faithfully mirroring hive/code's baseline toolset (read_file, edit_file,
// write_file, grep, find_files, run_shell, run_check) for head-to-head harness
// benchmarking and iteration.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
)

func main() {
	var (
		baseURL           = flag.String("base-url", "http://127.0.0.1:47535", "OpenAI/Hive gateway base URL (without /v1)")
		model             = flag.String("model", "coder", "model/mind id")
		effort            = flag.String("effort", "medium", "reasoning effort: off, low, medium, high")
		workdir           = flag.String("workdir", ".", "workspace directory")
		promptFlag        = flag.String("prompt", "", "prompt text")
		promptFile        = flag.String("prompt-file", "", "file containing prompt text")
		sessionDir        = flag.String("session-dir", "", "session dir (defaults to temp dir)")
		maxSteps          = flag.Int("max-steps", 80, "max tool steps per turn")
		maxGenTokens      = flag.Int("max-gen-tokens", 0, "hardware-invariant completion token budget (0 = unlimited)")
		maxUncachedTokens = flag.Int("max-uncached-tokens", 0, "hardware-invariant uncached prompt token budget (0 = unlimited)")
		timeoutSec        = flag.Int("timeout", 600, "overall wall timeout seconds (hang safety fuse)")
		ctxLen            = flag.Int("ctx", 262144, "context length")
	)
	flag.Parse()

	prompt := *promptFlag
	if *promptFile != "" {
		b, err := os.ReadFile(*promptFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, "read prompt-file:", err)
			os.Exit(2)
		}
		prompt = string(b)
	}
	if strings.TrimSpace(prompt) == "" {
		fmt.Fprintln(os.Stderr, "beekeeper-bench: -prompt or -prompt-file required")
		os.Exit(2)
	}

	absWork, err := filepath.Abs(*workdir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "workdir:", err)
		os.Exit(2)
	}

	sdir := *sessionDir
	if sdir == "" {
		sdir, err = os.MkdirTemp("", "beekeeper-bench-sess-*")
		if err != nil {
			fmt.Fprintln(os.Stderr, "mkdtemp:", err)
			os.Exit(2)
		}
		defer os.RemoveAll(sdir)
	}

	store, err := keeper.OpenSessionStore(sdir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open session:", err)
		os.Exit(2)
	}

	base := strings.TrimRight(*baseURL, "/")
	base = strings.TrimSuffix(base, "/v1")
	eng := engine.NewEasy(base, "")
	eng.Model = *model
	eng.Priority = "interactive"
	eng.ReasoningEffort = strings.TrimSpace(*effort)
	eng.PreserveThinking = !strings.EqualFold(strings.TrimSpace(*effort), "off")

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*timeoutSec)*time.Second)
	defer cancel()

	// Probe /v1/models best-effort for context length.
	activeCtx := *ctxLen
	if sh, err := eng.Attach(ctx, engine.Profile{}); err == nil && sh.Context > 0 {
		activeCtx = sh.Context
	}

	todos := keeper.NewTodoStore(sdir)
	compactor := keeper.NewFleetCompactor(base, nil)
	runner := &toolRunner{root: absWork, store: store, todos: todos}
	band1 := buildBand1(absWork)

	h := keeper.NewHarness(keeper.HarnessConfig{
		Store:                   store,
		Band1:                   band1,
		Tools:                   toolDefs(),
		Compactor:               compactor,
		Todos:                   todos,
		ReasoningEffort:         strings.TrimSpace(*effort),
		PreserveThinking:        !strings.EqualFold(strings.TrimSpace(*effort), "off"),
		ContextKey:              "beekeeper-bench:" + filepath.Base(sdir),
		Label:                   "beeKeeper",
		MaxSteps:                *maxSteps,
		MaxGenTokens:            *maxGenTokens,
		MaxUncachedPromptTokens: *maxUncachedTokens,
		Engine: func() (engine.Engine, string, int) {
			return eng, *model, activeCtx
		},
		ExecTool:         runner.execTool,
		FindSiblingTests: runner.findSiblingTests,
		OnEvent: func(ev keeper.Event) {
			switch ev.Kind {
			case "tool_call":
				fmt.Fprintf(os.Stderr, "[tool] %s %s\n", ev.Tool, ev.Args)
			case "tool_result":
				fmt.Fprintf(os.Stderr, "[res ] %s: %s\n", ev.Tool, ev.Text)
			case "warning", "fact":
				fmt.Fprintf(os.Stderr, "[%s] %s\n", ev.Kind, ev.Text)
			case "numbers":
				if ev.Numbers != nil {
					fmt.Fprintf(os.Stderr, "[nums] prompt=%d cached=%d gen=%d took=%s\n",
						ev.Numbers.PromptTokens, ev.Numbers.CachedTokens, ev.Numbers.GenTokens, ev.Numbers.Took.Round(time.Millisecond))
				}
			}
		},
	})

	ans, err := h.Turn(ctx, prompt)
	if err != nil {
		fmt.Fprintf(os.Stderr, "turn error: %v\n", err)
		if ans != "" {
			fmt.Println(ans)
		}
		os.Exit(1)
	}
	fmt.Println(ans)
}

func buildBand1(root string) string {
	return strings.TrimSpace(`You are beeKeeper, a surgical local coding agent running inside HiveOS.

Rules:
- Read before editing (batch independent reads/searches in one turn); make minimal, exact changes with edit_file or write_file.
- For multi-step work (3+ steps), put your plan in todo_list upfront and keep it live: mark one item in_progress when starting it and completed immediately when it finishes — never batch-check multiple items at the end.
- Scope verification to what you changed: run targeted tests, sibling/package tests, and changed-file type/lint checks if installed (check once with e.g. command -v mypy; use mypy --follow-imports=silent when a repo has pre-existing errors, and skip cleanly if absent). Never git stash your edits or launch unbounded full-monorepo suites.
- Keep answers concise, direct, and grounded in verified tool receipts from this turn.

` + repoMap(root))
}

func repoMap(root string) string {
	var files []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || name == "__pycache__" || name == "node_modules" || name == ".pytest_cache" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err == nil {
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(files)
	if len(files) <= 80 {
		return "Workspace: " + root + "\nFiles:\n- " + strings.Join(files, "\n- ")
	}
	// Large repo: show root-level files + compact 2-level directory summary so
	// src/ and tests/ are immediately visible instead of truncated behind .github/ or docs/.
	var rootFiles []string
	dirCounts := map[string]int{}
	dirSample := map[string]string{}
	for _, f := range files {
		parts := strings.Split(f, "/")
		if len(parts) == 1 {
			rootFiles = append(rootFiles, f)
			continue
		}
		key := parts[0]
		if len(parts) >= 3 {
			key = parts[0] + "/" + parts[1]
		}
		dirCounts[key]++
		if dirSample[key] == "" {
			dirSample[key] = f
		}
	}
	dirs := make([]string, 0, len(dirCounts))
	for k := range dirCounts {
		dirs = append(dirs, k)
	}
	sort.Strings(dirs)
	var b strings.Builder
	fmt.Fprintf(&b, "Workspace: %s (%d files total)\n", root, len(files))
	if len(rootFiles) > 0 {
		if len(rootFiles) > 20 {
			rootFiles = append(rootFiles[:20], fmt.Sprintf("... (%d more root files)", len(rootFiles)-20))
		}
		b.WriteString("Root files:\n- " + strings.Join(rootFiles, "\n- ") + "\n")
	}
	b.WriteString("Directories:\n")
	limit := len(dirs)
	if limit > 60 {
		limit = 60
	}
	for _, d := range dirs[:limit] {
		fmt.Fprintf(&b, "- %s/ (%d files, e.g. %s)\n", d, dirCounts[d], dirSample[d])
	}
	if len(dirs) > limit {
		fmt.Fprintf(&b, "- ... (%d more directories)\n", len(dirs)-limit)
	}
	return strings.TrimSpace(b.String())
}

func makeTool(name, desc string, props map[string]any, required []string) engine.Tool {
	schema := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	b, _ := json.Marshal(schema)
	var t engine.Tool
	t.Type = "function"
	t.Function.Name = name
	t.Function.Description = desc
	t.Function.Parameters = b
	return t
}

func toolDefs() []engine.Tool {
	return []engine.Tool{
		makeTool("read_file",
			"Read lines of a workspace file with line numbers. Use start_line and end_line for large files.",
			map[string]any{
				"path":       map[string]any{"type": "string", "description": "Workspace-relative file path"},
				"start_line": map[string]any{"type": "integer", "description": "1-based first line (default 1)"},
				"end_line":   map[string]any{"type": "integer", "description": "1-based last line inclusive (default start_line+249)"},
			}, []string{"path"}),
		makeTool("edit_file",
			"Replace an exact target snippet in an existing file. Records an undo checkpoint and returns a unified diff.",
			map[string]any{
				"path":        map[string]any{"type": "string", "description": "Workspace-relative file path"},
				"target":      map[string]any{"type": "string", "description": "Exact existing text to replace (include surrounding lines if not unique)"},
				"replacement": map[string]any{"type": "string", "description": "Complete replacement text"},
			}, []string{"path", "target", "replacement"}),
		makeTool("write_file",
			"Create a NEW file, overwrite a short file (<=80 lines), or append chunks (append=true). NEVER use write_file to rewrite an existing file >80 lines (it is always refused — use edit_file with targeted hunks instead). Keep new files/tests concise (<=4000 bytes per call).",
			map[string]any{
				"path":    map[string]any{"type": "string", "description": "Workspace-relative file path"},
				"content": map[string]any{"type": "string", "description": "File contents (or chunk to append when append=true)"},
				"append":  map[string]any{"type": "boolean", "description": "Append content to end of file instead of overwriting"},
			}, []string{"path", "content"}),
		makeTool("grep",
			"Search files in the workspace by regular expression, returning file:line:text matches.",
			map[string]any{
				"pattern": map[string]any{"type": "string", "description": "Regular expression pattern"},
				"path":    map[string]any{"type": "string", "description": "Optional subdirectory or file to search"},
				"glob":    map[string]any{"type": "string", "description": "Optional filename glob filter (e.g. *.go)"},
			}, []string{"pattern"}),
		makeTool("find_files",
			"Find workspace files matching a filename glob or substring.",
			map[string]any{
				"pattern": map[string]any{"type": "string", "description": "Optional glob or substring (e.g. *.go or route)"},
				"dir":     map[string]any{"type": "string", "description": "Optional workspace-relative subdirectory"},
			}, nil),
		makeTool("run_shell",
			"Run a shell command inside the workspace.",
			map[string]any{
				"command": map[string]any{"type": "string", "description": "Shell command to execute in workspace root"},
			}, []string{"command"}),
		makeTool("run_check",
			"Run the repository verification/test command and record its verified exit code.",
			map[string]any{
				"command": map[string]any{"type": "string", "description": "Optional verification command"},
			}, nil),
		keeper.TodoToolDef(),
	}
}

type toolRunner struct {
	root  string
	store *keeper.SessionStore
	todos *keeper.TodoStore
}

func (r *toolRunner) resolve(p string) (string, string, error) {
	if strings.TrimSpace(p) == "" {
		return "", "", fmt.Errorf("empty path")
	}
	var abs string
	if filepath.IsAbs(p) {
		abs = filepath.Clean(p)
	} else {
		abs = filepath.Clean(filepath.Join(r.root, p))
	}
	rel, err := filepath.Rel(r.root, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", "", fmt.Errorf("path %q escapes workspace", p)
	}
	return abs, filepath.ToSlash(rel), nil
}

func (r *toolRunner) execTool(ctx context.Context, name, rawArgs string, readOnly bool) keeper.ToolResult {
	args := map[string]any{}
	if strings.TrimSpace(rawArgs) != "" {
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			return keeper.ToolResult{Output: "error: invalid JSON arguments: " + err.Error()}
		}
	}
	switch name {
	case "read_file":
		return r.readFile(args)
	case "edit_file":
		return r.editFile(args)
	case "write_file":
		return r.writeFile(args)
	case "grep":
		return r.grep(args)
	case "find_files":
		return r.findFiles(args)
	case "run_shell":
		return r.runShell(ctx, args, false)
	case "run_check":
		return r.runShell(ctx, args, true)
	case "todo_list":
		return keeper.ExecTodoTool(r.todos, rawArgs)
	default:
		return keeper.ToolResult{Output: fmt.Sprintf("error: unknown tool %q", name)}
	}
}

func strArg(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func intArg(m map[string]any, k string, def int) int {
	v, ok := m[k]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	default:
		return def
	}
}

func (r *toolRunner) readFile(args map[string]any) keeper.ToolResult {
	abs, rel, err := r.resolve(strArg(args, "path"))
	if err != nil {
		return keeper.ToolResult{Output: "error: " + err.Error(), Denied: true}
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return keeper.ToolResult{Output: "error: " + err.Error()}
	}
	if bytes.IndexByte(raw[:min(len(raw), 1024)], 0) >= 0 {
		return keeper.ToolResult{Output: fmt.Sprintf("%s: binary file (%d bytes)", rel, len(raw))}
	}
	text := string(raw)
	lines := keeper.SplitLines(text)

	_, hasStart := args["start_line"]
	_, hasEnd := args["end_line"]
	// Large-file symbol map (BEEKEEPER_SYMBOLMAP): for genuinely large files
	// (>500 lines or >24 KiB) without an explicit range, return a symbol map +
	// 80-line head preview so the model jumps directly to the relevant handlers
	// without flooding context or triggering premature compaction.
	if !hasStart && !hasEnd && (len(lines) > 500 || len(raw) > 24000) {
		if syms := keeper.ExtractSymbols(rel, text); len(syms) > 0 {
			return keeper.ToolResult{Output: keeper.FormatSymbolMap(rel, text, 80)}
		}
	}

	start := intArg(args, "start_line", 1)
	if start < 1 {
		start = 1
	}
	end := intArg(args, "end_line", start+249)
	if end < start {
		end = start
	}
	// Anti-peep-hole expansion (v10): if the model asks for a tiny slice (<120
	// lines) with explicit start_line & end_line, widen to at least 120 lines
	// centered on the request so it doesn't burn 5-10 turns reading 5 lines/turn.
	const minExplicitWindow = 120
	if hasStart && hasEnd && len(lines) > minExplicitWindow && (end-start+1) < minExplicitWindow {
		mid := (start + end) / 2
		start = mid - minExplicitWindow/2
		if start < 1 {
			start = 1
		}
		end = start + minExplicitWindow - 1
		if end > len(lines) {
			end = len(lines)
			start = max(1, end-minExplicitWindow+1)
		}
	}
	if end-start > 499 {
		end = start + 499
	}
	if start > len(lines) {
		return keeper.ToolResult{Output: fmt.Sprintf("%s: %d lines total (requested start_line %d)", rel, len(lines), start)}
	}
	if end > len(lines) {
		end = len(lines)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%s (lines %d-%d of %d):\n", rel, start, end, len(lines))
	const maxBytes = 48 << 10
	for i := start; i <= end; i++ {
		line := fmt.Sprintf("%5d | %s\n", i, lines[i-1])
		if out.Len()+len(line) > maxBytes {
			fmt.Fprintf(&out, "... (truncated at 48 KiB; call read_file with start_line=%d to continue)\n", i)
			break
		}
		out.WriteString(line)
	}
	if end < len(lines) {
		fmt.Fprintf(&out, "... (%d more lines; call read_file with start_line=%d to continue)\n", len(lines)-end, end+1)
	}
	return keeper.ToolResult{Output: out.String()}
}

func (r *toolRunner) editFile(args map[string]any) keeper.ToolResult {
	p := strArg(args, "path")
	target := strArg(args, "target")
	repl := strArg(args, "replacement")
	abs, rel, err := r.resolve(p)
	if err != nil {
		return keeper.ToolResult{Output: "error: " + err.Error(), Denied: true}
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return keeper.ToolResult{Output: "error: " + err.Error()}
	}
	oldText := string(raw)
	outcome, err := keeper.ApplyEdit(oldText, target, repl, rel)
	if err != nil {
		return keeper.ToolResult{Output: "error: " + err.Error()}
	}
	if _, err := r.store.SaveCheckpoint(abs, rel); err != nil {
		return keeper.ToolResult{Output: "error saving undo checkpoint: " + err.Error()}
	}
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(abs); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.WriteFile(abs, []byte(outcome.NewText), mode); err != nil {
		return keeper.ToolResult{Output: "error: " + err.Error()}
	}
	diff := keeper.UnifiedDiff(rel, oldText, outcome.NewText, 3)
	var msg strings.Builder
	fmt.Fprintf(&msg, "edited %s (checkpoint saved)", rel)
	if outcome.Note != "" {
		msg.WriteByte(' ')
		msg.WriteString(outcome.Note)
	}
	if synErr := keeper.CheckSyntax(abs, []byte(outcome.NewText)); synErr != "" {
		fmt.Fprintf(&msg, "\n[SYNTAX ERROR in %s: %s — fix immediately]", rel, synErr)
	}
	msg.WriteByte('\n')
	msg.WriteString(clipText(diff, 8<<10))
	return keeper.ToolResult{
		Output: msg.String(),
		Diff:   diff,
	}
}

func boolArg(m map[string]any, k string) bool {
	v, ok := m[k]
	if !ok || v == nil {
		return false
	}
	b, ok := v.(bool)
	return ok && b
}

func (r *toolRunner) writeFile(args map[string]any) keeper.ToolResult {
	p := strArg(args, "path")
	content := strArg(args, "content")
	appendMode := boolArg(args, "append")
	abs, rel, err := r.resolve(p)
	if err != nil {
		return keeper.ToolResult{Output: "error: " + err.Error(), Denied: true}
	}
	if err := keeper.CheckWriteGuard(abs, rel, appendMode); err != nil {
		return keeper.ToolResult{
			Output: fmt.Sprintf("error: %v — DO NOT retry write_file on %s; use edit_file with targeted hunks instead.", err, rel),
			Denied: true,
		}
	}
	oldBytes, _ := os.ReadFile(abs)
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return keeper.ToolResult{Output: "error: " + err.Error()}
	}
	if _, err := r.store.SaveCheckpoint(abs, rel); err != nil {
		return keeper.ToolResult{Output: "error saving undo checkpoint: " + err.Error()}
	}
	newContent := content
	if appendMode {
		newContent = string(oldBytes) + content
	}
	if err := os.WriteFile(abs, []byte(newContent), 0o644); err != nil {
		return keeper.ToolResult{Output: "error: " + err.Error()}
	}
	diff := keeper.UnifiedDiff(rel, string(oldBytes), newContent, 3)
	var msg strings.Builder
	if appendMode {
		fmt.Fprintf(&msg, "appended %d bytes to %s (total %d bytes)", len(content), rel, len(newContent))
	} else {
		fmt.Fprintf(&msg, "wrote %s (%d bytes)", rel, len(newContent))
	}
	if synErr := keeper.CheckSyntax(abs, []byte(newContent)); synErr != "" {
		fmt.Fprintf(&msg, "\n[SYNTAX ERROR in %s: %s — fix immediately]", rel, synErr)
	}
	msg.WriteByte('\n')
	msg.WriteString(clipText(diff, 6<<10))
	return keeper.ToolResult{
		Output: msg.String(),
		Diff:   diff,
	}
}

func (r *toolRunner) grep(args map[string]any) keeper.ToolResult {
	pat := strArg(args, "pattern")
	if pat == "" {
		return keeper.ToolResult{Output: "error: pattern required"}
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return keeper.ToolResult{Output: "error: invalid regex: " + err.Error()}
	}
	searchRoot := r.root
	if sub := strArg(args, "path"); sub != "" {
		abs, _, err := r.resolve(sub)
		if err != nil {
			return keeper.ToolResult{Output: "error: " + err.Error(), Denied: true}
		}
		searchRoot = abs
	}
	glob := strArg(args, "glob")
	var matches []string
	const maxMatches = 120
	_ = filepath.WalkDir(searchRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || len(matches) >= maxMatches {
			return nil
		}
		if d.IsDir() {
			n := d.Name()
			if n == ".git" || n == "__pycache__" || n == "node_modules" || n == ".pytest_cache" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(r.root, p)
		relSlash := filepath.ToSlash(rel)
		if glob != "" {
			if !matchGlob(glob, relSlash, d.Name()) {
				return nil
			}
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		ln := 0
		for sc.Scan() {
			ln++
			line := sc.Text()
			if re.MatchString(line) {
				matches = append(matches, fmt.Sprintf("%s:%d:%s", filepath.ToSlash(rel), ln, clipText(line, 240)))
				if len(matches) >= maxMatches {
					break
				}
			}
		}
		return nil
	})
	if len(matches) == 0 {
		return keeper.ToolResult{Output: "no matches"}
	}
	return keeper.ToolResult{Output: strings.Join(matches, "\n")}
}

func (r *toolRunner) findFiles(args map[string]any) keeper.ToolResult {
	pat := strArg(args, "pattern")
	searchRoot := r.root
	if sub := strArg(args, "dir"); sub != "" {
		abs, _, err := r.resolve(sub)
		if err != nil {
			return keeper.ToolResult{Output: "error: " + err.Error(), Denied: true}
		}
		searchRoot = abs
	}
	var out []string
	_ = filepath.WalkDir(searchRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			n := d.Name()
			if n == ".git" || n == "__pycache__" || n == "node_modules" || n == ".pytest_cache" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(r.root, p)
		rel = filepath.ToSlash(rel)
		if pat == "" {
			out = append(out, rel)
			return nil
		}
		ok, _ := filepath.Match(pat, d.Name())
		if ok || strings.Contains(strings.ToLower(rel), strings.ToLower(pat)) {
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	if len(out) == 0 {
		return keeper.ToolResult{Output: "no files matched"}
	}
	if len(out) > 200 {
		out = append(out[:200], fmt.Sprintf("... (%d more)", len(out)-200))
	}
	return keeper.ToolResult{Output: strings.Join(out, "\n")}
}

func (r *toolRunner) runShell(ctx context.Context, args map[string]any, isCheck bool) keeper.ToolResult {
	cmdStr := strArg(args, "command")
	if cmdStr == "" && isCheck {
		if _, err := os.Stat(filepath.Join(r.root, "go.mod")); err == nil {
			cmdStr = "go test ./..."
		} else {
			cmdStr = "pytest -q"
		}
	}
	if cmdStr == "" {
		return keeper.ToolResult{Output: "error: command required"}
	}
	// GitGuard (v11): prevent destructive git commands (especially `git stash`,
	// `git reset --hard`, `git clean -f`) from wiping working fixes mid-turn.
	if reason := benchGitGuard(cmdStr); reason != "" {
		return keeper.ToolResult{Output: "error: refused by GitGuard: " + reason, Denied: true}
	}
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "bash", "-c", cmdStr)
	cmd.Dir = r.root
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	cmd.WaitDelay = 3 * time.Second
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		if cctx.Err() == context.DeadlineExceeded {
			exitCode = 124
			buf.WriteString("\n[command timed out after 90s — target specific test file(s), never an entire top-level repo directory]")
		} else if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
			buf.WriteString("\nerror: " + err.Error())
		}
	}
	out := keeper.ClipOutputHeadTail(buf.String(), 16<<10)
	res := keeper.ToolResult{
		Output: fmt.Sprintf("exit_code=%d\n%s", exitCode, out),
	}
	if isCheck || strings.Contains(cmdStr, "pytest") || strings.Contains(cmdStr, "unittest") ||
		strings.Contains(cmdStr, "go test") || strings.Contains(cmdStr, "make check") {
		res.Check = &keeper.CheckReceipt{
			Command:  cmdStr,
			ExitCode: exitCode,
			Passed:   exitCode == 0,
			Output:   out,
			At:       time.Now(),
		}
	}
	return res
}

// findSiblingTests maps edited non-test source files (e.g. src/smolvm/host/setup.py)
// to exact matching sibling test files in the repo (e.g. tests/test_setup.py) so the
// v10 anti-overfit gate verifies every edited module's own test file before exit.
func (r *toolRunner) findSiblingTests(editedFiles []string) []string {
	wantNames := map[string]bool{}
	for _, f := range editedFiles {
		norm := filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(f), "./"))
		base := filepath.Base(norm)
		low := strings.ToLower(base)
		if strings.HasPrefix(low, "test_") || strings.HasSuffix(low, "_test.py") || strings.HasSuffix(low, "_test.go") {
			continue
		}
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		if stem == "" || stem == "__init__" || stem == "main" || stem == "utils" || stem == "common" {
			continue
		}
		switch ext {
		case ".py":
			wantNames["test_"+stem+".py"] = true
			wantNames[stem+"_test.py"] = true
		case ".go":
			wantNames[stem+"_test.go"] = true
		}
	}
	if len(wantNames) == 0 {
		return nil
	}
	var found []string
	_ = filepath.WalkDir(r.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			n := d.Name()
			if n == ".git" || n == "__pycache__" || n == "node_modules" || n == ".pytest_cache" {
				return filepath.SkipDir
			}
			return nil
		}
		if wantNames[d.Name()] {
			if rel, rerr := filepath.Rel(r.root, p); rerr == nil {
				found = append(found, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	sort.Strings(found)
	if len(found) > 3 {
		found = found[:3]
	}
	return found
}

func matchGlob(glob, relSlash, baseName string) bool {
	if !strings.Contains(glob, "/") {
		ok, _ := filepath.Match(glob, baseName)
		return ok
	}
	pat := filepath.ToSlash(glob)
	pat = strings.TrimPrefix(pat, "./")
	for strings.HasPrefix(pat, "**/") {
		pat = strings.TrimPrefix(pat, "**/")
	}
	if ok, _ := filepath.Match(pat, relSlash); ok {
		return true
	}
	if !strings.Contains(pat, "/") {
		ok, _ := filepath.Match(pat, baseName)
		return ok
	}
	// Allow matching suffix segments for patterns like "tests/*.py" inside "pkg/tests/a.py".
	parts := strings.Split(relSlash, "/")
	for i := 1; i < len(parts); i++ {
		if ok, _ := filepath.Match(pat, strings.Join(parts[i:], "/")); ok {
			return true
		}
	}
	return false
}

var benchDestructiveGitRe = regexp.MustCompile(`(?i)\bgit\s+(stash\b|reset\s+--hard\b|clean\s+-[a-z]*f|checkout\s+--\s*\.\b|restore\s+\.\b)`)

func benchGitGuard(cmd string) string {
	if m := benchDestructiveGitRe.FindString(cmd); m != "" {
		return fmt.Sprintf("%q is blocked because it can discard your workspace edits (use targeted edit_file or inspect diffs with git diff instead)", m)
	}
	return ""
}

func clipText(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + fmt.Sprintf("\n... (truncated %d bytes)", len(s)-maxBytes)
}
