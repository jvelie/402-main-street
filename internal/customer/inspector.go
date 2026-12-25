package customer

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/x402-foundation/x402/go/v2/extensions/paymentidentifier"

	"github.com/jvelie/402-main-street/internal/bank"
)

// Inspector comes when every customer has left happy. Customers only have bad luck, but the inspector tries
// to get two things for one payment. In a shop that people copy, that must never work.
var Inspector = Customer{
	ID: "inspector", Group: Extra, Name: "Inspects the shop",
	Story: "Comes when everybody else is happy, and tries to get two things for one payment.",
	Wants: "one sale for one payment, every time",
	Rule:  specs + "schemes/exact/scheme_exact.md",
	visit: func(t *trip) error {
		for _, together := range [][]func(*trip) error{{crowd}, {twins}, {stranger, nonsense, headOnly}, spellings} {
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

// Twins are two payments for one order.
func twins(t *trip) error {
	t.note("inspector", "signs two payments for one order number, and sends both at once")
	price, err := t.priceOf("poem")
	if err != nil {
		return err
	}
	first, err := t.signFor("poem", price)
	if err != nil {
		return err
	}
	second, err := t.wallet.sign(t, price, first.number)
	if err != nil {
		return err
	}
	var a, b answer
	var both sync.WaitGroup
	both.Go(func() { a = t.order("poem", first) })
	both.Go(func() { b = t.order("poem", second) })
	both.Wait()
	switch paid := t.charges(1); {
	case paid != 1:
		return fmt.Errorf("paid %d times for one order number", paid)
	case !a.has("poem") && !b.has("poem"):
		return fmt.Errorf("paid for a poem, but got %s and %s", a, b)
	}
	return nil
}

// A stranger finds a payment on the blockchain, where everybody can see it. Only the order number isn't there.
func stranger(t *trip) error {
	t.note("inspector", "buys a joke, and comes back as a stranger who found the payment on the blockchain")
	price, err := t.priceOf("joke")
	if err != nil {
		return err
	}
	numbered, err := t.signFor("joke", price)
	if err != nil {
		return err
	}
	if err := t.fair("joke", t.order("joke", numbered)); err != nil {
		return err
	}
	if t.order("joke", numbered.renumbered()).has("joke") {
		return errors.New("a stranger got the joke with a payment from the blockchain and another order number")
	}

	price.extensions = nil
	plain, err := t.signFor("joke", price)
	if err != nil {
		return err
	}
	if err := t.fair("joke", t.order("joke", plain)); err != nil {
		return fmt.Errorf("without an order number, the customer %w", err)
	}
	if t.order("joke", plain).has("joke") {
		return errors.New("a stranger got the joke with a payment from the blockchain that had no order number")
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

// spellings are other ways to write a payment. One bank or another still takes them for the same payment.
var spellings = []func(*trip) error{
	spelled("its nonce in capital letters", nonce(func(n string) string { return "0x" + strings.ToUpper(n[2:]) })),
	spelled("no 0x before the nonce", nonce(func(n string) string { return n[2:] })),
	spelled("a space in the nonce", nonce(func(n string) string { return n[:9] + " " + n[9:] })),
	spelled("the first zero of the nonce missing", nonce(func(n string) string { return "0x" + n[3:] })),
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
		var payment *payment
		var nonce string
		for !strings.HasPrefix(nonce, "0x0") { // one that starts with a zero
			if payment, err = t.signFor("poem", price); err != nil {
				return err
			}
			_, nonce, _ = strings.Cut(payment.text(), `"nonce":"`)
			nonce, _, _ = strings.Cut(nonce, `"`)
		}
		odd := payment.renumbered().rewritten(func(text string) string { return change(text, nonce) })
		t.trouble(bank.Trouble{BadLine: true, Generous: true})
		var joke answer
		poem := t.orderAndMeanwhile("poem", payment, func() { joke = t.order("joke", odd) })
		if err := t.oneSale(joke, poem); err != nil {
			return fmt.Errorf("%w, the second time with %s", err, with)
		}
		return nil
	}
}

// text is what it says in a payment.
func (p payment) text() string {
	text, _ := base64.StdEncoding.DecodeString(p.value)
	return string(text)
}

// rewritten is the same payment in other words.
func (p payment) rewritten(change func(text string) string) *payment {
	p.value = base64.StdEncoding.EncodeToString([]byte(change(p.text())))
	return &p
}

// renumbered is the same payment for another order.
func (p payment) renumbered() *payment {
	return p.rewritten(func(text string) string {
		return strings.Replace(text, p.number, paymentidentifier.GeneratePaymentID(""), 1)
	})
}
