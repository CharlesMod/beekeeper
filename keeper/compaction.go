package keeper

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
)

// CompactionWorker describes one ready GPU-backed Hive frame/slot eligible to
// participate in parallel cross-frame context compaction.
type CompactionWorker struct {
	Frame       string
	Mind        string
	Phase       string
	Ctx         int
	PrefillTokS float64
	DecodeTokS  float64
	Slots       int
	InFlight    int
	GPUBacked   bool
}

type compactionDraft struct {
	lastNodeID  string
	fingerprint string // binds draft to the originating session/branch history
	nodeCount   int
	summary     string
	via         string
	at          time.Time
}

// ResetDraft discards any cached speculative compaction draft (e.g. when
// switching sessions, branching, or rewinding).
func (fc *FleetCompactor) ResetDraft() {
	if fc == nil {
		return
	}
	fc.mu.Lock()
	fc.draft = nil
	fc.mu.Unlock()
}

func draftFingerprint(nodes []TreeNode) string {
	if len(nodes) == 0 {
		return ""
	}
	first := nodes[0]
	last := nodes[len(nodes)-1]
	return shortHash(first.ID + ":" + first.Role + ":" + clipString(first.Content, 128) + "|" + last.ID + ":" + last.Role + ":" + clipString(last.Content, 128))
}

// FleetCompactor accelerates context compaction across ready GPU-backed Hive
// frames via the local Hive LLM gateway (ported from hermes/hive/compaction.py).
// It skips asleep and CPU-only frames so no slow straggler bottlenecks the map
// phase, runs map-reduce in parallel across 2+ GPU frames when the window is
// large, disables thinking, caps compaction max_tokens, and supports two-stage
// anticipatory background compaction at 65% context utilization so hitting 85%
// only needs to fold the small latest delta while preserving a verbatim recent tail.
type FleetCompactor struct {
	GatewayURL       string   // e.g. http://127.0.0.1:47535
	Token            string   // optional bearer token
	PreferredFrames  []string // optional preferred satellite frame names; empty means any non-primary ready GPU frame
	ExcludeFrame     string   // active primary/flagship execution frame to avoid contending with (dynamically updated by Harness)
	Parallel         bool     // enable 2+ GPU frame map-reduce (default true)
	Prewarm          bool     // enable anticipatory background compaction at 65% ctx (default true)
	MinParallelChars int      // default 20000
	MaxChunks        int      // default 3
	MaxOutputTokens  int      // default 1024
	Client           *http.Client

	mu            sync.Mutex
	prewarmLastAt map[string]time.Time
	draft         *compactionDraft
	specInFlight  chan struct{}
}

// SetExcludeFrame updates the active primary/flagship execution frame so
// background and map-reduce compaction always prefers idle satellite GPUs
// without evicting the primary conversation's KV cache.
func (fc *FleetCompactor) SetExcludeFrame(frame string) {
	if fc == nil {
		return
	}
	fc.mu.Lock()
	fc.ExcludeFrame = strings.TrimSpace(frame)
	fc.mu.Unlock()
}

// NewFleetCompactor creates a FleetCompactor configured for the local Hive gateway.
func NewFleetCompactor(gatewayURL string, preferredFrames []string) *FleetCompactor {
	if strings.TrimSpace(gatewayURL) == "" {
		gatewayURL = "http://127.0.0.1:47535"
	}
	return &FleetCompactor{
		GatewayURL:       strings.TrimRight(gatewayURL, "/"),
		PreferredFrames:  preferredFrames,
		Parallel:         true,
		Prewarm:          true,
		MinParallelChars: 20000,
		MaxChunks:        3,
		MaxOutputTokens:  1024,
		Client:           &http.Client{Timeout: 120 * time.Second},
		prewarmLastAt:    map[string]time.Time{},
	}
}

type arbiterFrameEntry struct {
	Frame        string  `json:"frame"`
	VRAMTotalGiB float64 `json:"vram_total_gib"`
	VRAMUsedGiB  float64 `json:"vram_used_gib"`
	Cards        []struct {
		ID      string `json:"id"`
		MiB     int    `json:"mib"`
		FreeMiB int    `json:"free_mib"`
	} `json:"cards"`
	Minds []struct {
		Name        string   `json:"name"`
		Phase       string   `json:"phase"`
		Wakes       bool     `json:"wakes"`
		Cards       []string `json:"cards"`
		CtxPerSlot  int      `json:"ctx_per_slot"`
		Slots       int      `json:"slots"`
		InFlight    int      `json:"in_flight"`
		PrefillTokS float64  `json:"prefill_tok_s"`
		DecodeTokS  float64  `json:"decode_tok_s"`
	} `json:"minds"`
}

func (f arbiterFrameEntry) vramGiB() (totalGiB, usedGiB float64) {
	if f.VRAMTotalGiB > 0 {
		return f.VRAMTotalGiB, f.VRAMUsedGiB
	}
	var totMiB, freeMiB int
	for _, c := range f.Cards {
		totMiB += c.MiB
		freeMiB += c.FreeMiB
	}
	if totMiB > 0 {
		used := totMiB - freeMiB
		if used < 0 {
			used = 0
		}
		return float64(totMiB) / 1024.0, float64(used) / 1024.0
	}
	return 0, 0
}

type arbiterPayload struct {
	Frame  string              `json:"frame"`
	Offers []arbiterFrameEntry `json:"offers"` // live HiveOS /v1/arbiter schema
	Frames []arbiterFrameEntry `json:"frames"` // compatibility schema
}

// DiscoverWorkers queries GET /v1/arbiter on the Hive gateway and returns ready,
// GPU-backed CompactionWorkers ordered by preferred frame list then prefill speed.
// Asleep and CPU-offloaded frames are strictly excluded from active GPU pools.
func (fc *FleetCompactor) DiscoverWorkers(ctx context.Context) ([]CompactionWorker, error) {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, fc.GatewayURL+"/v1/arbiter", nil)
	if err != nil {
		return nil, err
	}
	if fc.Token != "" {
		req.Header.Set("Authorization", "Bearer "+fc.Token)
	}
	client := fc.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("arbiter HTTP %d", resp.StatusCode)
	}
	var arb arbiterPayload
	if err := json.NewDecoder(resp.Body).Decode(&arb); err != nil {
		return nil, err
	}
	fc.mu.Lock()
	excl := fc.ExcludeFrame
	fc.mu.Unlock()
	return selectCompactionWorkersWithExclude(arb, fc.PreferredFrames, excl), nil
}

func selectCompactionWorkers(arb arbiterPayload, preferred []string) []CompactionWorker {
	return selectCompactionWorkersWithExclude(arb, preferred, "")
}

func selectCompactionWorkersWithExclude(arb arbiterPayload, preferred []string, excludeFrame string) []CompactionWorker {
	prefOrder := map[string]int{}
	for i, f := range preferred {
		if low := strings.ToLower(strings.TrimSpace(f)); low != "" {
			prefOrder[low] = i
		}
	}
	avoidLow := strings.ToLower(strings.TrimSpace(excludeFrame))
	if avoidLow == "" {
		avoidLow = strings.ToLower(strings.TrimSpace(arb.Frame))
	}

	entries := arb.Offers
	if len(entries) == 0 {
		entries = arb.Frames
	}
	var satelliteGPU []CompactionWorker
	var primaryGPU []CompactionWorker
	for _, f := range entries {
		low := strings.ToLower(strings.TrimSpace(f.Frame))
		isPrimary := avoidLow != "" && low == avoidLow
		vramTotal, vramUsed := f.vramGiB()
		var best *CompactionWorker
		for _, m := range f.Minds {
			if m.Phase != "ready" {
				continue
			}
			if m.CtxPerSlot > 0 && m.CtxPerSlot < 16384 {
				continue
			}
			// Detect GPU-backed vs CPU-only offload (matches hermes/hive 89dbfe058).
			gpuBacked := true
			if m.PrefillTokS > 0 {
				gpuBacked = m.PrefillTokS >= 80.0
			} else if vramTotal >= 8.0 && vramUsed < 2.0 {
				gpuBacked = false
			} else if vramTotal == 0 && len(m.Cards) == 0 {
				gpuBacked = false
			}
			if !gpuBacked {
				continue
			}
			w := CompactionWorker{
				Frame:       f.Frame,
				Mind:        m.Name,
				Phase:       m.Phase,
				Ctx:         m.CtxPerSlot,
				PrefillTokS: m.PrefillTokS,
				DecodeTokS:  m.DecodeTokS,
				Slots:       max(1, m.Slots),
				InFlight:    m.InFlight,
				GPUBacked:   true,
			}
			if best == nil || w.PrefillTokS > best.PrefillTokS || (w.PrefillTokS == best.PrefillTokS && w.Ctx > best.Ctx) {
				cp := w
				best = &cp
			}
		}
		if best != nil {
			if isPrimary {
				primaryGPU = append(primaryGPU, *best)
			} else {
				satelliteGPU = append(satelliteGPU, *best)
			}
		}
	}
	// Prefer non-primary ready GPU frames so background compaction never contends
	// with the active chat/flagship GPU; only use the primary frame if explicitly
	// preferred and no satellite ready GPU frames exist.
	readyGPU := satelliteGPU
	if len(readyGPU) == 0 && len(primaryGPU) > 0 && len(prefOrder) > 0 {
		for _, lw := range primaryGPU {
			if _, ok := prefOrder[strings.ToLower(lw.Frame)]; ok {
				readyGPU = append(readyGPU, lw)
			}
		}
	}

	// Filter out severely degraded straggler cards (e.g. <10 tok/s decode) when
	// healthier GPU satellites (>=15 tok/s) are ready so parallel map-reduce is
	// never bottlenecked by a straggler.
	hasHealthyFast := false
	for _, w := range readyGPU {
		if w.DecodeTokS >= 15.0 {
			hasHealthyFast = true
			break
		}
	}
	if hasHealthyFast {
		filtered := readyGPU[:0]
		for _, w := range readyGPU {
			if w.DecodeTokS > 0 && w.DecodeTokS < 10.0 {
				continue
			}
			filtered = append(filtered, w)
		}
		readyGPU = filtered
	}

	sort.Slice(readyGPU, func(i, j int) bool {
		// Prefer idle GPUs (InFlight == 0) first so background/anticipatory
		// compaction never slows an actively serving frame.
		idleI, idleJ := readyGPU[i].InFlight == 0, readyGPU[j].InFlight == 0
		if idleI != idleJ {
			return idleI
		}
		pi, oki := prefOrder[strings.ToLower(readyGPU[i].Frame)]
		pj, okj := prefOrder[strings.ToLower(readyGPU[j].Frame)]
		if !oki {
			pi = 999
		}
		if !okj {
			pj = 999
		}
		if pi != pj {
			return pi < pj
		}
		if readyGPU[i].PrefillTokS != readyGPU[j].PrefillTokS {
			return readyGPU[i].PrefillTokS > readyGPU[j].PrefillTokS
		}
		return readyGPU[i].Frame < readyGPU[j].Frame
	})
	return readyGPU
}

// CompactNodes summarizes older conversation nodes using ready GPU-backed Hive
// frames (map-reduce across 2+ GPU frames for large histories, single fast call
// otherwise, thinking explicitly off). Returns ("", nil) if no remote GPU frame
// is available so the caller cleanly falls back to local compaction.
func (fc *FleetCompactor) CompactNodes(ctx context.Context, nodes []TreeNode) (summary string, via string, err error) {
	if len(nodes) < 6 {
		return "", "", nil
	}
	workers, err := fc.DiscoverWorkers(ctx)
	if err != nil || len(workers) == 0 {
		return "", "", err
	}

	transcript := formatNodesForCompaction(nodes)
	minChars := fc.MinParallelChars
	if minChars <= 0 {
		minChars = 20000
	}
	maxOut := fc.MaxOutputTokens
	if maxOut <= 0 {
		maxOut = 1024
	}
	maxChunks := fc.MaxChunks
	if maxChunks <= 0 {
		maxChunks = 3
	}

	// Only map-reduce when 2+ distinct GPU frames are ready AND transcript is large.
	if fc.Parallel && len(workers) >= 2 && len(transcript) >= minChars {
		k := min(len(workers), maxChunks)
		chunks := splitEvenChunks(transcript, k)
		digests := make([]string, len(chunks))
		var wg sync.WaitGroup
		var firstErr error
		var errMu sync.Mutex
		for i, ch := range chunks {
			wg.Add(1)
			go func(idx int, chunkText string, w CompactionWorker) {
				defer wg.Done()
				prompt := fmt.Sprintf("Summarize chunk %d/%d of an engineering session into concise bullet points preserving exact file paths, symbol names, commands run, test results, and open bugs:\n\n%s",
					idx+1, len(chunks), chunkText)
				out, cerr := fc.callWorker(ctx, w, prompt, min(maxOut, 768))
				if cerr != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = cerr
					}
					errMu.Unlock()
					return
				}
				digests[idx] = strings.TrimSpace(out)
			}(i, ch, workers[i])
		}
		wg.Wait()
		if firstErr == nil {
			var combined strings.Builder
			for i, d := range digests {
				fmt.Fprintf(&combined, "### Part %d\n%s\n\n", i+1, d)
			}
			mergePrompt := "Merge these chronological session digests into one structured checkpoint (Goal, Files Changed, Verified Results, Open Issues/Next Steps). Be concise and preserve exact paths/SHAs:\n\n" + combined.String()
			merged, merr := fc.callWorker(ctx, workers[0], mergePrompt, maxOut)
			if merr == nil && strings.TrimSpace(merged) != "" {
				framesUsed := make([]string, 0, k)
				for i := 0; i < k; i++ {
					framesUsed = append(framesUsed, workers[i].Frame+"/"+workers[i].Mind)
				}
				return strings.TrimSpace(merged), "parallel(" + strings.Join(framesUsed, ",") + ")", nil
			}
		}
	}

	// Single fast GPU compaction call on the fastest ready worker.
	prompt := "Summarize this engineering session into one concise structured checkpoint (Goal, Files Changed, Verified Results, Open Issues/Next Steps). Preserve exact file paths, symbol names, and test outcomes:\n\n" + clipString(transcript, 48000)
	out, cerr := fc.callWorker(ctx, workers[0], prompt, maxOut)
	if cerr != nil {
		return "", "", cerr
	}
	return strings.TrimSpace(out), workers[0].Frame + "/" + workers[0].Mind, nil
}

func (fc *FleetCompactor) callWorker(ctx context.Context, w CompactionWorker, prompt string, maxTokens int) (string, error) {
	eng := engine.NewEasy(fc.GatewayURL, fc.Token)
	eng.Model = w.Mind
	eng.Priority = "worker"
	eng.Frame = w.Frame
	eng.StrictFrame = true
	if fc.Client != nil {
		eng.Client = fc.Client
	}
	rep, err := eng.Chat(ctx, engine.Request{
		Messages: []engine.Message{
			{Role: "system", Content: "You are a precise session compactor. Output plain structured markdown with zero filler."},
			{Role: "user", Content: prompt},
		},
		Sampler:   "structured",
		MaxTokens: maxTokens,
		Slot:      -1,
		NoCache:   true,
		Think:     "off",
	}, nil)
	if err != nil {
		return "", err
	}
	return rep.Content, nil
}

// StartSpeculative anticipates an upcoming context-limit compaction once
// prompt utilization crosses ~65% by asynchronously summarizing the older
// prefix of nodes on an idle GPU frame in the background while the active
// conversation keeps flowing uninterrupted. When the limit is later reached,
// CompactNodesWithDraft folds only the short delta since this draft and
// preserves the newest turns verbatim.
func (fc *FleetCompactor) StartSpeculative(nodes []TreeNode, onReady func(summary, via string, covered int)) {
	if fc == nil || !fc.Prewarm {
		return
	}
	const keepTail = 6
	if len(nodes) < keepTail+8 {
		return
	}
	prefix := append([]TreeNode(nil), nodes[:len(nodes)-keepTail]...)
	lastID := prefix[len(prefix)-1].ID
	if lastID == "" {
		return
	}

	fc.mu.Lock()
	if fc.specInFlight != nil {
		fc.mu.Unlock()
		return
	}
	if fc.draft != nil {
		if fc.draft.lastNodeID == lastID || (len(prefix)-fc.draft.nodeCount < 8 && time.Since(fc.draft.at) < 3*time.Minute) {
			fc.mu.Unlock()
			return
		}
	}
	done := make(chan struct{})
	fc.specInFlight = done
	fc.mu.Unlock()

	go func() {
		defer func() {
			fc.mu.Lock()
			if fc.specInFlight == done {
				fc.specInFlight = nil
			}
			fc.mu.Unlock()
			close(done)
		}()
		bgCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		summary, via, err := fc.CompactNodes(bgCtx, prefix)
		if err != nil || strings.TrimSpace(summary) == "" {
			return
		}
		fc.mu.Lock()
		fc.draft = &compactionDraft{
			lastNodeID:  lastID,
			fingerprint: draftFingerprint(prefix),
			nodeCount:   len(prefix),
			summary:     strings.TrimSpace(summary),
			via:         via,
			at:          time.Now(),
		}
		fc.mu.Unlock()
		if onReady != nil {
			onReady(strings.TrimSpace(summary), via, len(prefix))
		}
	}()
}

// CompactNodesWithDraft finalizes compaction when context reaches the limit:
//   - If an anticipatory background draft is still running, waits briefly for it.
//   - If a valid draft covers an earlier prefix of nodes, folds ONLY the short
//     delta since that draft on an idle GPU (or reuses the draft directly when
//     no delta exists) instead of re-compacting the whole history from scratch.
//   - Always appends a concise verbatim tail of the newest turns so recent
//     working context is never ditched on compaction.
func (fc *FleetCompactor) CompactNodesWithDraft(ctx context.Context, nodes []TreeNode) (summary string, via string, err error) {
	if len(nodes) < 6 {
		return "", "", nil
	}

	// Wait briefly if an anticipatory background draft is already almost done.
	fc.mu.Lock()
	inflight := fc.specInFlight
	fc.mu.Unlock()
	if inflight != nil {
		waitCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		select {
		case <-inflight:
		case <-waitCtx.Done():
		}
		cancel()
	}

	fc.mu.Lock()
	draft := fc.draft
	fc.mu.Unlock()

	const keepTail = 6
	tailStart := len(nodes) - keepTail
	if tailStart < 0 {
		tailStart = 0
	}
	recentTail := formatRecentTailForCompaction(nodes[tailStart:], 2800)

	if draft != nil && draft.lastNodeID != "" && draft.summary != "" {
		draftIdx := -1
		for i, n := range nodes {
			if n.ID == draft.lastNodeID {
				draftIdx = i
				break
			}
		}
		if draftIdx >= 0 && (draft.fingerprint == "" || draft.fingerprint == draftFingerprint(nodes[:draftIdx+1])) {
			// Consume draft once matched.
			fc.mu.Lock()
			if fc.draft == draft {
				fc.draft = nil
			}
			fc.mu.Unlock()

			deltaEnd := tailStart
			if deltaEnd < draftIdx+1 {
				deltaEnd = draftIdx + 1
			}
			delta := nodes[draftIdx+1 : deltaEnd]
			if len(delta) == 0 {
				return combineSummaryAndTail(draft.summary, recentTail), "anticipated(" + draft.via + ")", nil
			}
			workers, werr := fc.DiscoverWorkers(ctx)
			if werr == nil && len(workers) > 0 {
				deltaText := formatNodesForCompaction(delta)
				maxOut := fc.MaxOutputTokens
				if maxOut <= 0 {
					maxOut = 1024
				}
				mergePrompt := "Update this existing session checkpoint with ONLY the latest turns below into one cohesive, concise checkpoint (Goal, Files Changed, Verified Results, Open Issues/Next Steps). Preserve exact file paths, symbol names, and outcomes:\n\n" +
					"### Existing Checkpoint\n" + draft.summary + "\n\n### Latest Turns\n" + clipString(deltaText, 24000)
				merged, merr := fc.callWorker(ctx, workers[0], mergePrompt, maxOut)
				if merr == nil && strings.TrimSpace(merged) != "" {
					return combineSummaryAndTail(strings.TrimSpace(merged), recentTail), "anticipated-delta(" + workers[0].Frame + "/" + workers[0].Mind + ")", nil
				}
			}
			// Even if the fast delta call couldn't reach a worker, preserve the
			// anticipated draft + compact delta summary + verbatim tail rather than ditching context!
			fallbackDelta := formatRecentTailForCompaction(delta, 1800)
			merged := draft.summary
			if fallbackDelta != "" {
				merged += "\n\n### Subsequent turns\n" + fallbackDelta
			}
			return combineSummaryAndTail(merged, recentTail), "anticipated-local(" + draft.via + ")", nil
		}
	}

	// No usable draft: compact older prefix and preserve the newest turns verbatim.
	older := nodes[:tailStart]
	if len(older) < 6 {
		older = nodes
		recentTail = ""
	}
	base, via, cerr := fc.CompactNodes(ctx, older)
	if cerr != nil || strings.TrimSpace(base) == "" {
		return "", "", cerr
	}
	return combineSummaryAndTail(base, recentTail), via, nil
}

func combineSummaryAndTail(summary, recentTail string) string {
	summary = strings.TrimSpace(summary)
	recentTail = strings.TrimSpace(recentTail)
	if recentTail == "" {
		return summary
	}
	if summary == "" {
		return recentTail
	}
	return summary + "\n\n### Most Recent Context (Preserved Verbatim)\n" + recentTail
}

func formatRecentTailForCompaction(nodes []TreeNode, maxChars int) string {
	if len(nodes) == 0 {
		return ""
	}
	var lines []string
	used := 0
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		var entry string
		switch n.Role {
		case "user":
			entry = fmt.Sprintf("- User: %s", firstLineClip(n.Content, 360))
		case "assistant":
			if strings.TrimSpace(n.Content) != "" {
				entry = fmt.Sprintf("- Assistant: %s", firstLineClip(n.Content, 360))
			} else if len(n.ToolCalls) > 0 {
				names := make([]string, 0, len(n.ToolCalls))
				for _, tc := range n.ToolCalls {
					names = append(names, tc.Function.Name)
				}
				entry = fmt.Sprintf("- Assistant called: %s", strings.Join(names, ", "))
			}
		case "tool":
			entry = fmt.Sprintf("- Tool %s: %s", n.ToolName, firstLineClip(n.Content, 260))
		}
		if entry == "" {
			continue
		}
		if used+len(entry)+1 > maxChars && len(lines) > 0 {
			break
		}
		lines = append(lines, entry)
		used += len(entry) + 1
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return strings.Join(lines, "\n")
}

// IdentifyAskIndices asks a fast idle satellite GPU to identify the 0-based
// indices of the user messages in userMsgs that form "the ask" — the initial
// task/request message plus any follow-up user messages that add requirements,
// constraints, or scope changes. Only indices are returned so the caller pins
// the exact verbatim text from SessionStore without any paraphrasing/telephoning.
// Fast-paths 0/1 messages with zero network calls and falls back cleanly to
// SelectAskIndicesHeuristic on any error.
func (fc *FleetCompactor) IdentifyAskIndices(ctx context.Context, userMsgs []TreeNode) ([]int, error) {
	if len(userMsgs) == 0 {
		return nil, nil
	}
	if len(userMsgs) == 1 {
		return []int{0}, nil
	}
	if fc == nil {
		return SelectAskIndicesHeuristic(userMsgs, 4), nil
	}
	ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	workers, err := fc.DiscoverWorkers(ictx)
	if err != nil || len(workers) == 0 {
		return SelectAskIndicesHeuristic(userMsgs, 4), err
	}
	// Limit classification view to at most the first 24 user messages (clipped
	// for classification only; the pinned text comes verbatim from SessionStore).
	n := len(userMsgs)
	if n > 24 {
		n = 24
	}
	var b strings.Builder
	b.WriteString("Below are numbered user messages from a coding/engineering conversation.\n")
	b.WriteString("Identify the message containing the initial core task/ask, plus any follow-up user messages that add or refine requirements, constraints, preferences, or scope changes to include as \"the ask\".\n")
	b.WriteString("Exclude pure chitchat, greetings, status pings, or one-word acknowledgements.\n")
	b.WriteString("Reply with ONLY valid JSON of the form {\"ask_indices\":[...]} using 1-based message numbers (at most 5 numbers).\n\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "[%d] %s\n", i+1, firstLineClip(userMsgs[i].Content, 280))
	}
	out, cerr := fc.callWorker(ictx, workers[0], b.String(), 96)
	if cerr != nil {
		return SelectAskIndicesHeuristic(userMsgs, 4), cerr
	}
	parsed := parseAskIndicesJSON(out, len(userMsgs))
	if len(parsed) == 0 {
		return SelectAskIndicesHeuristic(userMsgs, 4), nil
	}
	return parsed, nil
}

func parseAskIndicesJSON(raw string, total int) []int {
	s := strings.TrimSpace(raw)
	if l := strings.IndexByte(s, '{'); l >= 0 {
		if r := strings.LastIndexByte(s, '}'); r > l {
			s = s[l : r+1]
		}
	}
	var obj struct {
		AskIndices []int `json:"ask_indices"`
	}
	if err := json.Unmarshal([]byte(s), &obj); err != nil {
		// Also accept bare JSON array like [2, 4].
		var arr []int
		if lb := strings.IndexByte(raw, '['); lb >= 0 {
			if rb := strings.LastIndexByte(raw, ']'); rb > lb {
				_ = json.Unmarshal([]byte(raw[lb:rb+1]), &arr)
			}
		}
		obj.AskIndices = arr
	}
	seen := map[int]bool{}
	var out []int
	for _, oneBased := range obj.AskIndices {
		idx := oneBased - 1
		if idx >= 0 && idx < total && !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
			if len(out) >= 5 {
				break
			}
		}
	}
	sort.Ints(out)
	return out
}

// MaybePrewarm speculatively pings configured compaction frames in the
// background once prompt utilization crosses 60%, throttled by a 5-min cooldown.
func (fc *FleetCompactor) MaybePrewarm(ctx context.Context) {
	if !fc.Prewarm || len(fc.PreferredFrames) == 0 {
		return
	}
	now := time.Now()
	var due []string
	fc.mu.Lock()
	for _, f := range fc.PreferredFrames {
		low := strings.ToLower(strings.TrimSpace(f))
		if low == "" {
			continue
		}
		if last, ok := fc.prewarmLastAt[low]; !ok || now.Sub(last) > 5*time.Minute {
			fc.prewarmLastAt[low] = now
			due = append(due, f)
		}
	}
	fc.mu.Unlock()
	if len(due) == 0 {
		return
	}
	go func() {
		pctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = fc.DiscoverWorkers(pctx)
	}()
}

func formatNodesForCompaction(nodes []TreeNode) string {
	var b strings.Builder
	for _, n := range nodes {
		switch n.Role {
		case "user":
			fmt.Fprintf(&b, "[USER] %s\n", clipString(n.Content, 1200))
		case "assistant":
			if n.Content != "" {
				fmt.Fprintf(&b, "[ASSISTANT] %s\n", clipString(n.Content, 1200))
			}
			for _, tc := range n.ToolCalls {
				fmt.Fprintf(&b, "[TOOL_CALL] %s(%s)\n", tc.Function.Name, clipString(tc.Function.Arguments, 300))
			}
		case "tool":
			fmt.Fprintf(&b, "[TOOL_RESULT %s] %s\n", n.ToolName, clipString(n.Content, 800))
		case "compact":
			fmt.Fprintf(&b, "[PRIOR_SUMMARY]\n%s\n", n.Content)
		}
	}
	return b.String()
}

func splitEvenChunks(s string, k int) []string {
	if k <= 1 || len(s) < 2 {
		return []string{s}
	}
	lines := strings.Split(s, "\n")
	if len(lines) < k {
		return []string{s}
	}
	per := (len(lines) + k - 1) / k
	var chunks []string
	for i := 0; i < len(lines); i += per {
		end := min(i+per, len(lines))
		chunks = append(chunks, strings.Join(lines[i:end], "\n"))
	}
	return chunks
}
