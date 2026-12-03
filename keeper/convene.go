package keeper

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

const maxConveneConcurrency = 16

// Participant is one mind on any frame invited into a multi-mind Convene.
type Participant struct {
	Name  string
	Frame string
	Ask   func(ctx context.Context, question string) (string, error)
}

// ConveneAnswer records one participant's raw answer or failure honestly.
type ConveneAnswer struct {
	Name   string `json:"name"`
	Frame  string `json:"frame,omitempty"`
	Answer string `json:"answer,omitempty"`
	Err    error  `json:"-"`
	ErrMsg string `json:"err,omitempty"`
}

// Dissent captures a dissenting participant and their point so synthesis never
// flattens disagreement away.
type Dissent struct {
	Participant string `json:"participant"`
	Point       string `json:"point"`
}

// ConveneResult is the structured, dissent-preserving output of Convene.
type ConveneResult struct {
	Question  string          `json:"question"`
	Answers   []ConveneAnswer `json:"answers"`
	Consensus string          `json:"consensus"`
	Dissents  []Dissent       `json:"dissents,omitempty"`
	Summary   string          `json:"summary"`
}

// SynthesizeFn optionally synthesizes the collected answers and detected
// dissents into (consensus, dissents, summary). Convene guarantees that
// detected dissents remain explicitly preserved in the final result and summary.
type SynthesizeFn func(ctx context.Context, question string, answers []ConveneAnswer, dissents []Dissent) (consensus string, preserved []Dissent, summary string, err error)

// Convene fans out question concurrently across all participants, records
// every answer and error honestly, identifies dissenting views, and returns a
// synthesis that explicitly preserves dissent.
func Convene(ctx context.Context, question string, participants []Participant, synthesize SynthesizeFn) (ConveneResult, error) {
	res := ConveneResult{
		Question: strings.TrimSpace(question),
		Answers:  make([]ConveneAnswer, len(participants)),
	}
	if len(participants) == 0 {
		res.Summary = "No participants convened."
		return res, nil
	}

	type conveneItem struct {
		idx int
		ans ConveneAnswer
	}
	sem := make(chan struct{}, min(len(participants), maxConveneConcurrency))
	ch := make(chan conveneItem, len(participants))

	for i, p := range participants {
		go func(idx int, part Participant) {
			ans := ConveneAnswer{Name: part.Name, Frame: part.Frame}
			defer func() {
				if r := recover(); r != nil {
					ans.Err = fmt.Errorf("participant panicked: %v", r)
					ans.ErrMsg = ans.Err.Error()
				}
				ch <- conveneItem{idx: idx, ans: ans}
			}()
			if part.Ask == nil {
				ans.Err = errors.New("participant has no Ask function")
				ans.ErrMsg = ans.Err.Error()
				return
			}
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				ans.Err = ctx.Err()
				ans.ErrMsg = ans.Err.Error()
				return
			}
			if err := ctx.Err(); err != nil {
				ans.Err = err
				ans.ErrMsg = err.Error()
				return
			}
			reply, err := part.Ask(ctx, question)
			ans.Answer = strings.TrimSpace(reply)
			if err != nil {
				ans.Err = err
				ans.ErrMsg = err.Error()
			}
		}(i, p)
	}

	received := make([]bool, len(participants))
collect:
	for collected := 0; collected < len(participants); collected++ {
		select {
		case item := <-ch:
			res.Answers[item.idx] = item.ans
			received[item.idx] = true
		case <-ctx.Done():
		drain:
			for {
				select {
				case item := <-ch:
					res.Answers[item.idx] = item.ans
					received[item.idx] = true
				default:
					break drain
				}
			}
			err := ctx.Err()
			for i, p := range participants {
				if !received[i] {
					res.Answers[i] = ConveneAnswer{
						Name:   p.Name,
						Frame:  p.Frame,
						Err:    err,
						ErrMsg: err.Error(),
					}
				}
			}
			break collect
		}
	}

	var valid []ConveneAnswer
	var failed []ConveneAnswer
	for i := range res.Answers {
		a := &res.Answers[i]
		if a.Err != nil || a.Answer == "" {
			if a.Err == nil && a.Answer == "" {
				a.Err = errors.New("empty answer")
				a.ErrMsg = a.Err.Error()
			}
			failed = append(failed, *a)
			continue
		}
		valid = append(valid, *a)
	}

	if len(valid) == 0 {
		res.Consensus = "No consensus: no participant returned a usable answer."
		res.Summary = formatConveneSummary(res.Consensus, nil, failed)
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		return res, nil
	}

	consensus, detected := analyzeConvene(valid)
	res.Consensus = consensus
	res.Dissents = detected

	if err := ctx.Err(); err != nil {
		res.Summary = formatConveneSummary(res.Consensus, res.Dissents, failed)
		return res, err
	}

	if synthesize != nil {
		synConsensus, synDissents, synSummary, err := synthesize(ctx, question, append([]ConveneAnswer(nil), res.Answers...), append([]Dissent(nil), detected...))
		if err == nil {
			if strings.TrimSpace(synConsensus) != "" {
				res.Consensus = strings.TrimSpace(synConsensus)
			}
			if len(synDissents) > 0 {
				res.Dissents = synDissents
			} else if len(detected) > 0 {
				// Never flatten away detected dissent.
				res.Dissents = detected
			}
			res.Summary = ensureDissentInSummary(strings.TrimSpace(synSummary), res.Consensus, res.Dissents, failed)
			return res, nil
		}
		// Fall back honestly to deterministic synthesis if custom synthesizer failed.
	}

	res.Summary = formatConveneSummary(res.Consensus, res.Dissents, failed)
	return res, nil
}

func analyzeConvene(valid []ConveneAnswer) (consensus string, dissents []Dissent) {
	if len(valid) == 1 {
		a := valid[0]
		return fmt.Sprintf("%s: %s", a.Name, a.Answer), nil
	}

	var posIdx, negIdx []int
	for i, a := range valid {
		switch classifyStance(a.Answer) {
		case 1:
			posIdx = append(posIdx, i)
		case -1:
			negIdx = append(negIdx, i)
		}
	}

	// 1. Stance-based majority/minority split (e.g. 2 agree/proceed vs 1 opposes/warns).
	if len(posIdx) > 0 && len(negIdx) > 0 {
		var majority, minority []int
		if len(posIdx) > len(negIdx) {
			majority, minority = posIdx, negIdx
		} else if len(negIdx) > len(posIdx) {
			majority, minority = negIdx, posIdx
		} else {
			// Tie: no majority consensus; preserve all disagreeing viewpoints explicitly.
			for _, idx := range negIdx {
				dissents = append(dissents, Dissent{Participant: valid[idx].Name, Point: valid[idx].Answer})
			}
			var parts []string
			for _, idx := range posIdx {
				parts = append(parts, fmt.Sprintf("%s: %s", valid[idx].Name, valid[idx].Answer))
			}
			consensus = "Split view (no majority); side A: " + strings.Join(parts, "; ")
			return consensus, dissents
		}
		for _, idx := range minority {
			dissents = append(dissents, Dissent{Participant: valid[idx].Name, Point: valid[idx].Answer})
		}
		var parts []string
		for _, idx := range majority {
			parts = append(parts, fmt.Sprintf("%s (%s)", valid[idx].Name, valid[idx].Answer))
		}
		consensus = fmt.Sprintf("Majority (%d/%d): %s", len(majority), len(valid), strings.Join(parts, "; "))
		return consensus, dissents
	}

	// 2. Lexical outlier check when stances are all neutral or same sign.
	if len(valid) >= 3 {
		n := len(valid)
		wordSets := make([]map[string]bool, n)
		for i, a := range valid {
			wordSets[i] = conveneContentWords(a.Answer)
		}
		sumSim := make([]float64, n)
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				sim := jaccardSet(wordSets[i], wordSets[j])
				sumSim[i] += sim
				sumSim[j] += sim
			}
		}
		avgSim := make([]float64, n)
		denom := float64(n - 1)
		var total float64
		for i := 0; i < n; i++ {
			avgSim[i] = sumSim[i] / denom
			total += avgSim[i]
		}
		mean := total / float64(n)
		minIdx := 0
		for i := 1; i < len(avgSim); i++ {
			if avgSim[i] < avgSim[minIdx] {
				minIdx = i
			}
		}
		if mean > 0.15 && avgSim[minIdx] < mean*0.55 {
			dissents = append(dissents, Dissent{Participant: valid[minIdx].Name, Point: valid[minIdx].Answer})
			var parts []string
			for i, a := range valid {
				if i == minIdx {
					continue
				}
				parts = append(parts, fmt.Sprintf("%s (%s)", a.Name, a.Answer))
			}
			consensus = fmt.Sprintf("Majority (%d/%d): %s", len(valid)-1, len(valid), strings.Join(parts, "; "))
			return consensus, dissents
		}
	}

	// All aligned: summarize consensus with each participant named.
	var parts []string
	for _, a := range valid {
		parts = append(parts, fmt.Sprintf("%s (%s)", a.Name, a.Answer))
	}
	consensus = fmt.Sprintf("Aligned (%d/%d): %s", len(valid), len(valid), strings.Join(parts, "; "))
	return consensus, nil
}

func formatConveneSummary(consensus string, dissents []Dissent, failed []ConveneAnswer) string {
	var b strings.Builder
	b.WriteString("Consensus: ")
	b.WriteString(consensus)
	if len(dissents) > 0 {
		b.WriteString("\nDissent preserved:")
		for _, d := range dissents {
			fmt.Fprintf(&b, "\n- %s dissents: %s", d.Participant, d.Point)
		}
	}
	if len(failed) > 0 {
		b.WriteString("\nErrors / unavailable:")
		for _, f := range failed {
			msg := f.ErrMsg
			if msg == "" && f.Err != nil {
				msg = f.Err.Error()
			}
			fmt.Fprintf(&b, "\n- %s: %s", f.Name, msg)
		}
	}
	return b.String()
}

func ensureDissentInSummary(summary, consensus string, dissents []Dissent, failed []ConveneAnswer) string {
	if summary == "" {
		return formatConveneSummary(consensus, dissents, failed)
	}
	lower := strings.ToLower(summary)
	var missing []Dissent
	for _, d := range dissents {
		if !strings.Contains(lower, strings.ToLower(d.Participant)) {
			missing = append(missing, d)
		}
	}
	var b strings.Builder
	b.WriteString(summary)
	if len(missing) > 0 {
		b.WriteString("\nDissent preserved:")
		for _, d := range missing {
			fmt.Fprintf(&b, "\n- %s dissents: %s", d.Participant, d.Point)
		}
	}
	if len(failed) > 0 {
		var missingErr []ConveneAnswer
		for _, f := range failed {
			if !strings.Contains(lower, strings.ToLower(f.Name)) {
				missingErr = append(missingErr, f)
			}
		}
		if len(missingErr) > 0 {
			b.WriteString("\nErrors / unavailable:")
			for _, f := range missingErr {
				fmt.Fprintf(&b, "\n- %s: %s", f.Name, f.ErrMsg)
			}
		}
	}
	return b.String()
}

var (
	proCues = []string{
		"yes", "agree", "proceed", "recommend", "approve", "go ahead", "ship", "deploy",
		"safe", "support", "in favor", "good idea", "ready", "enable",
	}
	conCues = []string{
		"no,", "no.", "disagree", "against", "avoid", "do not", "don't", "dont", "reject",
		"oppose", "hold off", "wait", "risk", "risky", "unsafe", "block", "abort", "caution",
		"dissent", "not ready", "too risky", "instead", "however",
	}
)

func classifyStance(text string) int {
	trimmed := strings.ToLower(strings.TrimSpace(text))
	if trimmed == "no" || strings.HasPrefix(trimmed, "no ") {
		return -1
	}
	lo := " " + trimmed + " "
	pro, con := 0, 0
	for _, c := range proCues {
		if strings.Contains(lo, c) {
			pro++
		}
	}
	for _, c := range conCues {
		if strings.Contains(lo, c) {
			con++
		}
	}
	if con > pro {
		return -1
	}
	if pro > con {
		return 1
	}
	return 0
}

var conveneStop = map[string]bool{
	"the": true, "a": true, "an": true, "and": true, "or": true, "but": true, "to": true,
	"of": true, "in": true, "on": true, "for": true, "with": true, "is": true, "are": true,
	"be": true, "it": true, "we": true, "i": true, "this": true, "that": true, "should": true,
}

func conveneContentWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(w) < 2 || conveneStop[w] {
			continue
		}
		out[w] = true
	}
	return out
}

func jaccardSet(a, b map[string]bool) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}
