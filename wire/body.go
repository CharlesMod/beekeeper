package wire

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/CharlesMod/bees/anatomy/spine/contracts"
)

// Body is a bee's body in another process, joined over the spine's wire as
// lines of JSON: it says its plug first, then readings and receipts; it is
// sent calls. It is the spine's hand for the acts it declares.
//
// The spine has its own join for such a plug (PlugLines), which says each
// reading to the spine apart from the receipts. The runner needs two things
// it does not give: every reading handed on to centralComplex too, and the
// readings a body said before a receipt said before that receipt is
// answered, so an act's effect is on the board at the next step. So the
// readings are queued here, in the order they came, and the host says them
// to the spine and the store at its step boundaries (README, misfits).
type Body struct {
	Plug contracts.Plug

	wmu     sync.Mutex
	w       io.Writer
	mu      sync.Mutex
	queue   []contracts.Reading
	waiting map[string]chan contracts.Receipt
	arrived chan struct{} // something came, or the stream ended
	ended   bool
}

// JoinBody reads the body's plug from r and starts reading what it says.
func JoinBody(r io.Reader, w io.Writer) (*Body, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	if !sc.Scan() {
		return nil, fmt.Errorf("the body said nothing before its stream ended (%v)", sc.Err())
	}
	m, err := contracts.ParseMessage(sc.Bytes())
	if err != nil || m.Plug == nil {
		return nil, fmt.Errorf("the body's first line is not a plug")
	}
	b := &Body{Plug: *m.Plug, w: w, waiting: map[string]chan contracts.Receipt{}, arrived: make(chan struct{}, 1)}
	go func() {
		for sc.Scan() {
			m, err := contracts.ParseMessage(sc.Bytes())
			if err != nil {
				continue
			}
			b.mu.Lock()
			switch {
			case m.Reading != nil:
				b.queue = append(b.queue, *m.Reading)
			case m.Receipt != nil:
				if ch, ok := b.waiting[m.Receipt.Call.ID]; ok {
					delete(b.waiting, m.Receipt.Call.ID)
					ch <- *m.Receipt
				}
			}
			b.mu.Unlock()
			b.poke()
		}
		b.mu.Lock()
		b.ended = true
		for id, ch := range b.waiting {
			delete(b.waiting, id)
			close(ch)
		}
		b.mu.Unlock()
		b.poke()
	}()
	return b, nil
}

func (b *Body) poke() {
	select {
	case b.arrived <- struct{}{}:
	default:
	}
}

// Arrived is signalled when the body says something or its stream ends.
func (b *Body) Arrived() <-chan struct{} { return b.arrived }

// Take hands over the readings said since the last take, in order.
func (b *Body) Take() []contracts.Reading {
	b.mu.Lock()
	defer b.mu.Unlock()
	q := b.queue
	b.queue = nil
	return q
}

// Ended says whether the body's stream has ended.
func (b *Body) Ended() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ended
}

// Do sends the body a call and waits for its receipt: the spine's Hand. A
// body that ends before it answers leaves the act not known.
func (b *Body) Do(ctx context.Context, call contracts.Call) contracts.Receipt {
	ch := make(chan contracts.Receipt, 1)
	b.mu.Lock()
	if b.ended {
		b.mu.Unlock()
		return contracts.Receipt{Call: call, Outcome: contracts.NotKnown, Exit: -1, Said: "the body has ended"}
	}
	b.waiting[call.ID] = ch
	b.mu.Unlock()
	b.wmu.Lock()
	b.w.Write(contracts.Message{Call: &call}.Line())
	b.wmu.Unlock()
	select {
	case r, ok := <-ch:
		if !ok {
			return contracts.Receipt{Call: call, Outcome: contracts.NotKnown, Exit: -1, Said: "the body ended before it answered"}
		}
		return r
	case <-ctx.Done():
		return contracts.Receipt{Call: call, Outcome: contracts.NotKnown, Exit: -1, Said: "stopped before the body answered"}
	}
}
