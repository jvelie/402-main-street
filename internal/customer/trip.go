// Package customer sends customers into a shop and finds out who leaves happy.
package customer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jvelie/402-main-street/internal/bank"
)

// Customer is somebody who visits a shop.
type Customer struct {
	ID    string `json:"id"`
	Group string `json:"group"`
	Name  string `json:"name"`
	Story string `json:"story"`
	Wants string `json:"wants"`
	Rule  string `json:"rule,omitempty"` // where x402 itself asks shops for this

	visit func(*trip) error // returns why the customer is unhappy
}

// Shop is what a customer has to know about a shop.
type Shop struct {
	URL   string
	PayTo string // the shop's account at the bank
}

// Visit is how it went.
type Visit struct {
	Customer string `json:"customer"`
	Happy    bool   `json:"happy"`
	Problem  string `json:"problem,omitempty"`
	Talk     []Line `json:"talk"`
}

// Line is something that was said or done during a visit.
type Line struct {
	At   time.Duration `json:"at"`
	Who  string        `json:"who"`
	Said string        `json:"said"`
}

func (l Line) String() string { return fmt.Sprintf("%5.2f s  %-9s %s", l.At.Seconds(), l.Who, l.Said) }

// patience is how long a customer waits for an answer.
const patience = 20 * time.Second

// Send sends the customer to a shop that uses this bank.
func (c Customer) Send(ctx context.Context, shop Shop, b *bank.Bank) Visit {
	t := newTrip(ctx, shop, b)
	v := Visit{Customer: c.ID, Happy: true}
	if err := c.visit(t); err != nil {
		v.Happy, v.Problem = false, err.Error()
	}
	v.Talk = t.heard()
	return v
}

// trip is one visit while it happens.
type trip struct {
	ctx    context.Context
	shop   Shop
	bank   *bank.Bank
	web    *http.Client
	wallet *wallet
	origin string // the website a browser is on, if the customer uses one
	start  time.Time

	mu   sync.Mutex
	talk []Line
	bell map[string]time.Time // when the bank first answered a question about this customer
}

func newTrip(ctx context.Context, shop Shop, b *bank.Bank) *trip {
	return &trip{ctx: ctx, shop: shop, bank: b, start: time.Now(), web: &http.Client{Transport: &http.Transport{}},
		bell: map[string]time.Time{}}
}

// heard ends the trip and returns everything that was said. A slow shop may still be talking to the bank.
func (t *trip) heard() []Line {
	t.web.CloseIdleConnections()
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.talk)
}

func (t *trip) note(who, format string, args ...any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.talk = append(t.talk, Line{At: time.Since(t.start), Who: who, Said: fmt.Sprintf(format, args...)})
}

func (t *trip) trouble(trouble bank.Trouble) { t.bank.Trouble(t.wallet.address, trouble) }

// statement lists what the customer paid. Before the first payment is signed, there is no wallet.
func (t *trip) statement() []bank.Transfer {
	if t.wallet == nil {
		return nil
	}
	return t.bank.Statement(t.wallet.address)
}

func (t *trip) wait(d time.Duration) {
	select {
	case <-time.After(d):
	case <-t.ctx.Done():
	}
}

// hear writes down what the bank answered, and when.
func (t *trip) hear(c bank.Call) {
	t.note("shop", "asks the bank to %s the payment: %s", c.What, c.Answer)
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, question := range []string{c.What, "anything"} {
		if _, before := t.bell[question]; !before {
			t.bell[question] = time.Now()
		}
	}
}

// A moment is when something goes wrong. It depends on what the shop does and not on the clock,
// because a busy computer must not change who leaves happy.
type moment func(*trip) bool

// whileMaking is half a second after the shop first asked the bank something, when it is busy with the poem.
func whileMaking(t *trip) bool { return t.passed("anything", 500*time.Millisecond) }

// whilePaying is when the money has moved, but nobody has told the shop.
func whilePaying(t *trip) bool { return len(t.statement()) > 0 }

// passed tells whether the bank answered a question some time ago.
func (t *trip) passed(question string, ago time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	at, heard := t.bell[question]
	return heard && time.Since(at) >= ago
}

// until waits for a moment, but not longer than a customer would.
func (t *trip) until(m moment) {
	for start := time.Now(); !m(t) && t.ctx.Err() == nil && time.Since(start) < patience; {
		t.wait(10 * time.Millisecond)
	}
}

// answer is what came back from the shop.
type answer struct {
	status  int    // 0 if nothing came back
	problem string // why nothing came back
	head    http.Header
	body    []byte
}

func (a answer) String() string {
	if a.status == 0 {
		return a.problem
	}
	return fmt.Sprintf("%d %s", a.status, http.StatusText(a.status))
}

// has tells whether an answer contains the thing the customer ordered, and not just "undefined".
func (a answer) has(item string) bool {
	var goods struct{ Item, Text string }
	return a.status == http.StatusOK && json.Unmarshal(a.body, &goods) == nil && goods.Item == item && len(goods.Text) >= 20
}

// check says what is wrong if the thing that the customer ordered isn't there.
func (a answer) check(item string) error {
	switch {
	case a.has(item):
		return nil
	case a.status == http.StatusOK:
		return fmt.Errorf("got something else instead of the %s: %.80s", item, a.body)
	default:
		return fmt.Errorf("got %s instead of the %s", a, item)
	}
}

// public tells whether anybody on the way to the customer may keep an answer, and give it to others.
func (a answer) public() bool {
	rules := strings.ToLower(strings.Join(a.head.Values("Cache-Control"), ","))
	return strings.Contains(rules, "public") || strings.Contains(rules, "s-maxage")
}

// order asks for something, with a payment or without.
func (t *trip) order(item string, p *payment) answer {
	what := "orders the " + item
	if p != nil {
		what += ", with a payment"
	}
	return t.get(what, "/buy?item="+item, p, nil)
}

// comeBack orders again with a payment that was sent before.
func (t *trip) comeBack(item string, p *payment) answer {
	return t.patiently("comes back for the "+item+", with the same payment", item, p)
}

// patiently orders something. If the shop asks for a moment, the customer waits and orders again.
func (t *trip) patiently(what, item string, p *payment) answer {
	for start := time.Now(); ; {
		a := t.get(what, "/buy?item="+item, p, nil)
		moment, busy := a.busy()
		if !busy || time.Since(start)+moment > patience {
			return a
		}
		t.wait(moment)
	}
}

// orderAndMeanwhile orders something that takes a while, and does something else while the shop is busy with it.
func (t *trip) orderAndMeanwhile(item string, p *payment, do func()) answer {
	var a answer
	var both sync.WaitGroup
	both.Go(func() { a = t.order(item, p) })
	both.Go(func() {
		t.until(whileMaking)
		do()
	})
	both.Wait()
	return a
}

// busy tells whether the shop is still working on the order, and when the customer should ask again.
func (a answer) busy() (time.Duration, bool) {
	switch a.status {
	case http.StatusAccepted, http.StatusConflict, http.StatusTooEarly, http.StatusTooManyRequests, http.StatusServiceUnavailable:
		later := a.head.Get("Retry-After")
		if seconds, err := strconv.Atoi(later); err == nil {
			return max(time.Duration(seconds)*time.Second, time.Second), true
		}
		date, err := http.ParseTime(later)
		return max(time.Until(date), time.Second), err == nil
	}
	return 0, false
}

// get asks the shop for something. If there is a moment to lose the connection, that happens then.
func (t *trip) get(what, path string, p *payment, lost moment) answer {
	t.note("customer", "%s", what)
	ctx, cancel := context.WithCancel(t.ctx)
	defer cancel()
	if lost != nil {
		go func() {
			t.until(func(t *trip) bool { return lost(t) || ctx.Err() != nil })
			cancel()
		}()
	}
	a := t.request(ctx, http.MethodGet, path, func(h http.Header) {
		if p != nil {
			h.Set(p.header, p.value)
		}
	})
	switch {
	case a.status == 0 && lost != nil:
		t.note("customer", "loses the connection")
	case a.status == 0:
		t.note("customer", "gets %s", a)
	default:
		t.note("shop", "%s", a.summary())
	}
	return a
}

// summary is an answer in a few words, with what the shop gave as the reason.
func (a answer) summary() string {
	if a.status == http.StatusOK {
		return a.String()
	}
	var said struct{ Error string }
	if a.status == http.StatusPaymentRequired {
		if notice, err := a.notice(); err == nil {
			said.Error = notice.Error
		}
	} else if json.Unmarshal(a.body, &said) != nil {
		said.Error, _, _ = strings.Cut(strings.TrimSpace(string(a.body)), "\n")
	}
	if said.Error == "" {
		return a.String()
	}
	if words := []rune(said.Error); len(words) > 120 {
		said.Error = string(words[:120]) + "..."
	}
	return a.String() + ": " + said.Error
}

func (t *trip) request(ctx context.Context, method, path string, prepare func(http.Header)) answer {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, t.shop.URL+path, nil)
	if err != nil {
		return answer{problem: err.Error()}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "402-main-street")
	if t.origin != "" {
		req.Header.Set("Origin", t.origin)
	}
	prepare(req.Header)

	resp, err := t.web.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return answer{problem: fmt.Sprintf("no answer within %s", patience)}
		}
		return answer{problem: "a broken connection"}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return answer{problem: "half an answer"}
	}
	return answer{status: resp.StatusCode, head: resp.Header, body: body}
}

// preflight asks what a browser asks before it sends a header the shop has to agree to.
func (t *trip) preflight(path, header string) error {
	t.note("browser", "asks whether the page may send %s", header)
	a := t.request(t.ctx, http.MethodOptions, path, func(h http.Header) {
		h.Set("Access-Control-Request-Method", http.MethodGet)
		h.Set("Access-Control-Request-Headers", strings.ToLower(header))
	})
	t.note("shop", "%s", a)
	if a.status < 200 || a.status > 299 {
		return fmt.Errorf("the shop answered its question (OPTIONS) with %s", a)
	}
	if err := a.shows(t.origin, ""); err != nil {
		return err
	}
	if !lists(a.head, "Access-Control-Allow-Headers", header) {
		return fmt.Errorf("Access-Control-Allow-Headers doesn't name %s", header)
	}
	return nil
}

// charges waits for the money to stop moving, and returns how often the customer paid.
func (t *trip) charges(expected int) int {
	for deadline := time.Now().Add(2 * time.Second); len(t.statement()) < expected && time.Now().Before(deadline); {
		t.wait(50 * time.Millisecond)
	}
	t.wait(300 * time.Millisecond) // for a charge that comes on top
	return len(t.statement())
}

// fair is nil if the customer has what they ordered and paid for it once.
func (t *trip) fair(item string, a answer) error {
	paid, missing := t.charges(1), a.check(item)
	switch {
	case missing != nil && paid > 0:
		return fmt.Errorf("paid, but %w", missing)
	case missing != nil:
		return missing
	case paid == 0:
		return fmt.Errorf("got the %s, but the shop never collected the money", item)
	case paid > 1:
		return fmt.Errorf("got the %s, but paid %d times", item, paid)
	}
	return nil
}

// turnedAway is nil if the customer was told what is wrong and kept the money.
func (t *trip) turnedAway(a answer, told bool, wants string) error {
	switch paid := t.charges(0); {
	case paid > 0:
		return fmt.Errorf("paid for nothing, and got %s", a)
	case !told:
		return fmt.Errorf("got %s, but wants %s", a, wants)
	default:
		return nil
	}
}
