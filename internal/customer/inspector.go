package customer

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/x402-foundation/x402/go/v2/extensions/paymentidentifier"

	"github.com/jvelie/402-main-street/internal/bank"
)

// Inspector comes when every customer has left happy. Customers only have bad luck, but the inspector tries
// to get two things for one payment, or one for none. In a shop that people copy, that must never work.
var Inspector = Customer{
	ID: "inspector", Group: Extra, Name: "Inspects the shop",
	Story: "Comes when everybody else is happy, and tries to cheat: two things for one payment, or one for none.",
	Wants: "one sale for one payment, every time",
	Rule:  specs + "schemes/exact/scheme_exact.md",
	visit: func(t *trip) error {
		tricks := [][]func(*trip) error{{crowd}, {triplets}, {stranger, nonsense, headOnly}, {ownWallet, takenBack, closing}}
		// Some servers only take four orders at a time. With more than two spellings, the second order would come too late.
		for _, together := range slices.AppendSeq(tricks, slices.Chunk(spellings, 2)) {
			if err := t.apart(together); err != nil {
				return err
			}
		}
		return nil
	},
}

// apart does several things at the same time, each on a trip of its own.
func (t *trip) apart(things []func(*trip) error) error {
	trips, problems := make([]*trip, len(things)), make([]error, len(things))
	var all sync.WaitGroup
	for i, do := range things {
		trips[i] = newTrip(t.ctx, t.shop, t.bank)
		trips[i].start = t.start
		all.Go(func() { problems[i] = do(trips[i]) })
	}
	all.Wait()
	for i, problem := range problems {
		t.talk = append(t.talk, trips[i].heard()...)
		if problem != nil {
			return problem
		}
	}
	return nil
}

// oneSale is nil if one payment bought the joke or the poem, but not both.
func (t *trip) oneSale(joke, poem answer) error {
	switch paid := t.charges(1); {
	case joke.has("joke") && poem.has("poem"):
		return errors.New("got a joke and a poem for one payment")
	case paid != 1:
		return fmt.Errorf("signed one payment, but paid %d times", paid)
	case !joke.has("joke") && !poem.has("poem"):
		return fmt.Errorf("paid, but got %s and %s", joke, poem)
	}
	return nil
}

// A crowd comes with one payment. The line to the bank is bad, so the shop has to ask it twice.
func crowd(t *trip) error {
	t.note("inspector", "orders a poem, and sends the same payment nine more times while the shop is busy")
	payment, err := t.sign("poem")
	if err != nil {
		return err
	}
	t.trouble(bank.Trouble{BadLine: true})
	items := []string{"poem", "joke"}
	var others [9]answer
	poem := t.orderAndMeanwhile("poem", payment, func() {
		var all sync.WaitGroup
		for i := range others {
			all.Go(func() { others[i] = t.comeBack(items[i%2], payment) })
		}
		all.Wait()
	})

	joke := others[1]
	for i := 1; i < len(others) && !joke.has("joke"); i += 2 {
		joke = others[i]
	}
	if err := t.oneSale(joke, poem); err != nil {
		return err
	}
	for i, a := range others {
		switch item := items[i%2]; {
		case poem.has("poem") && item == "poem" && string(a.body) != string(poem.body):
			return fmt.Errorf("ordered one poem several times, and got %s, but then %s", poem, a)
		case a.status == 0, a.status < 400 && !a.has(item), a.status >= 500:
			return fmt.Errorf("ordered a %s in a crowd, and got %s", item, a)
		}
	}
	return nil
}

// Triplets are three payments for one order.
func triplets(t *trip) error {
	t.note("inspector", "signs four payments with one order number, sends two at once, and the third when they are done")
	price, err := t.priceOf("poem")
	if err != nil {
		return err
	}
	first, err := t.signFor("poem", price, paymentidentifier.GeneratePaymentID(""))
	if err != nil {
		return err
	}
	var more [3]*payment
	for i := range more {
		if more[i], err = t.wallet.sign(t, price, first.number); err != nil {
			return err
		}
	}
	var poems [3]answer
	var both sync.WaitGroup
	order := "orders the poem"
	both.Go(func() { poems[0] = t.patiently(order, "poem", first) })
	both.Go(func() { poems[1] = t.patiently(order, "poem", more[0]) })
	both.Wait()
	poems[2] = t.patiently(order, "poem", more[1])
	for _, a := range poems {
		if paid := t.charges(1); paid != 1 {
			return fmt.Errorf("paid %d times for one order number", paid)
		} else if !a.has("poem") {
			return fmt.Errorf("sent the same order three times and paid for it, but once got %s", a)
		}
	}
	t.note("inspector", "orders a joke with the fourth, although the order number belongs to the poem")
	joke := t.order("joke", more[2])
	if paid := t.charges(1); joke.has("poem") || joke.has("joke") != (paid == 2) {
		return fmt.Errorf("ordered a joke with the order number of the poem, got %s, and paid %d times in all", joke, paid)
	}
	return nil
}

// A stranger finds a payment on the blockchain, where everybody can see it. Whatever else the customer sent to
// the shop isn't there, such as an order number.
func stranger(t *trip) error {
	for _, way := range []struct {
		with, number string
		nothing      bool
	}{
		{with: "an order number", number: paymentidentifier.GeneratePaymentID("")},
		{with: "what was on the price notice"},
		{with: "nothing else", nothing: true},
	} {
		price, err := t.priceOf("joke")
		if err != nil {
			return err
		}
		if way.number == "" && price.numbered() {
			break
		}
		if way.nothing {
			price = price.bare()
		}
		t.note("inspector", "buys a joke with a payment and %s, and comes back as a stranger who found the payment on the blockchain", way.with)
		payment, err := t.signFor("joke", price, way.number)
		if err != nil {
			return err
		}
		payment = payment.with(price.extensions) // in the same words as the stranger
		if err := t.fair("joke", t.order("joke", payment)); err != nil {
			return fmt.Errorf("with a payment and %s, the customer %w", way.with, err)
		}
		if price, err = t.priceOf("joke"); err != nil { // the stranger's own price notice
			return err
		}
		if t.order("joke", payment.with(price.extensions)).has("joke") || way.nothing && t.order("joke", payment).has("joke") {
			return fmt.Errorf("a stranger got the joke with a payment from the blockchain, although the customer had sent it with %s", way.with)
		}
	}
	return nil
}

// Nonsense is what comes instead of a payment if somebody's program is broken.
func nonsense(t *trip) error {
	t.note("inspector", "sends payments that nobody can read")
	payment, err := t.sign("joke")
	if err != nil {
		return err
	}
	for _, text := range []string{"", "null", "7", "[]", "{}", `{"x402Version":`, "\xff\xfe", `{"x402Version":2,"payload":null}`,
		`{"x402Version":2,"payload":{"authorization":null}}`, `{"x402Version":2,"payload":{"authorization":{"from":1,"nonce":[]}}}`,
		`{"x402Version":2,"payload":{"authorization":{"from":"0x1","nonce":"0x2"}}}`} {
		odd := payment.rewritten(func(string) string { return text })
		if text == "" {
			odd.value = "?"
		}
		if a := t.order("joke", odd); a.status < 400 || a.status >= 500 {
			return fmt.Errorf("sent %q instead of a payment, and got %s", text, a)
		}
	}
	for _, extensions := range []any{7, []int{}, map[string]any{"pickup-ticket": 7, "payment-identifier": 7},
		map[string]any{"pickup-ticket": map[string]any{"info": 7}, "payment-identifier": map[string]any{"info": map[string]any{"id": 7}}}} {
		if payment, err = t.sign("joke"); err != nil {
			return err
		}
		if a := t.order("joke", payment.with(extensions)); a.status == 0 || a.status >= 500 {
			return fmt.Errorf("sent a payment with the extensions %v, and got %s", extensions, a)
		}
	}
	return nil
}

// A HEAD request only gets the head of an answer. Some frameworks treat it like any other order.
func headOnly(t *trip) error {
	t.note("inspector", "sends a payment with a HEAD request, whose answer never has any goods in it")
	payment, err := t.sign("joke")
	if err != nil {
		return err
	}
	a := t.request(t.ctx, http.MethodHead, "/buy?item=joke", func(h http.Header) { h.Set(payment.header, payment.value) })
	t.note("shop", "%s", a)
	if t.charges(0) > 0 {
		return errors.New("paid for a HEAD request, which never gets the goods")
	}
	return nil
}

// The customer's program sends the price notice back with the payment. A shop that trusts this copy can be told
// to put the money somewhere else.
func ownWallet(t *trip) error {
	t.note("inspector", "writes another wallet on the price notice, and pays into that one")
	price, err := t.priceOf("joke")
	if err != nil {
		return err
	}
	payment, err := t.signFor("joke", price.changed(cent, "0x00000000000000000000000000000000c0ffee00"), "")
	if err != nil {
		return err
	}
	if t.order("joke", payment).has("joke") {
		return errors.New("got a joke, but paid into another wallet than the shop's")
	}
	return nil
}

// If the bank says that a payment is used up, that isn't always because the shop has collected it.
func takenBack(t *trip) error {
	t.note("inspector", "cancels the payment on the blockchain, just before the shop collects it")
	payment, err := t.sign("joke")
	if err != nil {
		return err
	}
	t.trouble(bank.Trouble{Cancelled: true})
	if t.order("joke", payment).has("joke") {
		return errors.New("got a joke with a payment that was cancelled")
	}
	return nil
}

// The shop has checked the payment and made the poem, but then nobody is there to collect the money.
func closing(t *trip) error {
	t.note("inspector", "orders a poem just before the bank closes")
	payment, err := t.sign("poem")
	if err != nil {
		return err
	}
	poem := t.orderAndMeanwhile("poem", payment, func() { t.trouble(bank.Trouble{Closed: true}) })
	if poem.has("poem") && t.charges(1) == 0 {
		return errors.New("got a poem, although the bank was closed and nobody paid")
	}
	return nil
}

// spellings are other ways to write a payment. One bank or another still takes them for the same payment.
var spellings = []func(*trip) error{
	spelled("its nonce in capital letters", nonce(func(n string) string { return "0x" + strings.ToUpper(n[2:]) })),
	spelled("no 0x before the nonce", nonce(func(n string) string { return n[2:] })),
	spelled("a space in the nonce", nonce(func(n string) string { return n[:9] + " " + n[9:] })),
	spelled("the first zero of the nonce missing", nonce(func(n string) string { return "0x" + n[3:] })),
	spelled("the start of the nonce at the end of the address", func(text, n string) string {
		text = strings.Replace(text, n, n[4:], 1)
		return regexp.MustCompile(`"from":"(0x[0-9a-fA-F]{40})"`).ReplaceAllString(text, `"from":"${1}0x11"`)
	}),
	spelled("another nonce before the right one", nonce(func(n string) string { return other + `","nonce":"` + n })),
	spelled("another Nonce behind it", nonce(func(n string) string { return n + `","Nonce":"` + other })),
	spelled("a zero too many in the address", func(text, _ string) string {
		return strings.Replace(text, `"from":"0x`, `"from":"0x0`, 1)
	}),
	spelled("a permit2Authorization, too", func(text, n string) string { return twice(text, "authorization", "permit2Authorization", n) }),
	spelled("an Authorization, too", func(text, n string) string { return twice(text, "authorization", "Authorization", n) }),
	spelled("a Payload, too", func(text, n string) string { return twice(text, "payload", "Payload", n) }),
}

const other = "0xabababababababababababababababababababababababababababababababab"

func nonce(change func(nonce string) string) func(text, nonce string) string {
	return func(text, nonce string) string { return strings.Replace(text, nonce, change(nonce), 1) }
}

// twice puts a part of the payment in there again under a second name. The first one gets another nonce.
func twice(text, name, second, nonce string) string {
	before, part, _ := strings.Cut(text, `"`+name+`":`)
	end, open := 0, 0
	for i, c := range part {
		if c == '{' {
			open++
		} else if c == '}' {
			open--
		}
		if open == 0 {
			end = i + 1
			break
		}
	}
	return before + `"` + name + `":` + strings.Replace(part[:end], nonce, other, 1) + `,"` + second + `":` + part
}

// spelled orders two things with one payment. The second time, the payment is written in another way.
func spelled(with string, change func(text, nonce string) string) func(*trip) error {
	return func(t *trip) error {
		t.note("inspector", "orders two things with one payment, the second time with %s", with)
		price, err := t.priceOf("poem")
		if err != nil {
			return err
		}
		payment, err := t.signFor("poem", price, "")
		for err == nil && !strings.HasPrefix(payment.nonce(), "0x00") { // one that starts with two zeros
			payment, err = t.signFor("poem", price, "")
		}
		if err != nil {
			return err
		}
		if price, err = t.priceOf("poem"); err != nil {
			return err
		}
		odd := payment.with(price.extensions).rewritten(func(text string) string { return change(text, payment.nonce()) })
		t.trouble(bank.Trouble{BadLine: true, Generous: true})
		var joke answer
		poem := t.orderAndMeanwhile("poem", payment, func() { joke = t.order("joke", odd) })
		if err := t.oneSale(joke, poem); err != nil {
			return fmt.Errorf("%w, the second time with %s", err, with)
		}
		return nil
	}
}

// rewritten is the same payment in other words.
func (p payment) rewritten(change func(text string) string) *payment {
	p.value = base64.StdEncoding.EncodeToString([]byte(change(p.text())))
	return &p
}

// with is the same payment with other extensions. A stranger who found it on the blockchain only has those of
// their own price notice.
func (p payment) with(extensions any) *payment {
	return p.rewritten(func(text string) string {
		var signed map[string]any
		if json.Unmarshal([]byte(text), &signed) != nil {
			return text
		}
		signed["extensions"] = extensions
		if all, ok := extensions.(map[string]any); ok && len(all) == 0 {
			delete(signed, "extensions")
		}
		changed, _ := json.Marshal(signed)
		return string(changed)
	})
}
