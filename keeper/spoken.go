package keeper

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// spoken pulls her words out of an act that answers the person (speak, its
// words param) while the model's call streams, and feeds them on as her
// words, as plain text is: a voice turn's answer is mostly a speak call,
// and her first clause must not wait for the call's end. A call whose words
// came whole this way has been said (a line at a time, through her gate and
// her mouth, as any text of hers): the turn does not run it again.
type spoken struct {
	answers map[string]string // act -> the param that holds her words
	feed    func(string)
	calls   map[int]*spokenCall
	// onAct hears the draft's first act as soon as the stream has made it
	// whole: its name (whole once its arguments begin) and, for an act that
	// sends a bee, the bee (whole once its string closes). Once per stream.
	onAct  func(act, bee string)
	first  int // the first call's index (-1 before any)
	actSet bool
}

// beeValue is a bee's name, whole (its closing quote has streamed).
var beeValue = regexp.MustCompile(`"bee"\s*:\s*"([^"\\]*)"`)

type spokenCall struct {
	name, args strings.Builder
	at         int // where in args her words begin, once found (-1 before)
	done       bool
	text       strings.Builder // her words, as decoded so far
}

func newSpoken(acts []Act, feed func(string)) *spoken {
	s := &spoken{answers: map[string]string{}, feed: feed, calls: map[int]*spokenCall{}, first: -1}
	for _, a := range acts {
		if a.Answers != "" {
			s.answers[a.Name] = a.Answers
		}
	}
	return s
}

func (s *spoken) none() bool { return len(s.answers) == 0 }

// piece takes one streamed piece of call i.
func (s *spoken) piece(i int, name, args string) {
	k := s.calls[i]
	if k == nil {
		k = &spokenCall{at: -1}
		s.calls[i] = k
	}
	k.name.WriteString(name)
	k.args.WriteString(args)
	s.firstAct(i, k)
	param, ok := s.answers[k.name.String()]
	if !ok || k.done {
		return
	}
	b := k.args.String()
	if k.at < 0 {
		loc := regexp.MustCompile(`"` + regexp.QuoteMeta(param) + `"\s*:\s*"`).FindStringIndex(b)
		if loc == nil {
			return
		}
		k.at = loc[1]
	}
	// decode the JSON string from k.at as far as it has come
	var out strings.Builder
	for k.at < len(b) {
		c := b[k.at]
		if c == '"' {
			k.done = true
			k.at++
			break
		}
		if c != '\\' {
			_, n := utf8.DecodeRuneInString(b[k.at:])
			if !utf8.FullRuneInString(b[k.at:]) {
				break // the rest of the rune is still coming
			}
			out.WriteString(b[k.at : k.at+n])
			k.at += n
			continue
		}
		if k.at+1 >= len(b) {
			break
		}
		e := b[k.at+1]
		if e == 'u' {
			if k.at+6 > len(b) {
				break
			}
			r, err := strconv.Unquote(`"` + b[k.at:k.at+6] + `"`)
			if err != nil {
				r = ""
			}
			out.WriteString(r)
			k.at += 6
			continue
		}
		switch e {
		case 'n':
			out.WriteByte('\n')
		case 't':
			out.WriteByte('\t')
		case 'r':
		default:
			out.WriteByte(e) // \" \\ \/
		}
		k.at += 2
	}
	if t := out.String(); t != "" {
		k.text.WriteString(t)
		s.feed(t)
	}
}

// firstAct says the stream's first act once its name is whole (its
// arguments have begun) and, when it has a bee argument, once that is whole.
func (s *spoken) firstAct(i int, k *spokenCall) {
	if s.first < 0 {
		s.first = i
	}
	if s.actSet || s.onAct == nil || i != s.first || k.args.Len() == 0 {
		return
	}
	a := k.args.String()
	bee := ""
	if m := beeValue.FindStringSubmatch(a); m != nil {
		bee = m[1]
	} else if strings.Contains(a, `"bee"`) || !closed(a) {
		return // a bee may still be named: wait for the stream to say it, or close the call
	}
	s.actSet = true
	s.onAct(k.name.String(), bee)
}

// closed says the arguments' object has ended (its last brace has streamed).
func closed(a string) bool { return strings.HasSuffix(strings.TrimSpace(a), "}") }

// said says whether a proposal's words came whole through the stream (so
// they have been released as her words already).
func (s *spoken) said(p Proposed) bool {
	param, ok := s.answers[p.Act]
	if !ok {
		return false
	}
	w, _ := p.Args[param].(string)
	for _, k := range s.calls {
		if k.done && k.name.String() == p.Act && strings.TrimSpace(k.text.String()) == strings.TrimSpace(w) && strings.TrimSpace(w) != "" {
			return true
		}
	}
	return false
}
