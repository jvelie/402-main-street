package customer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/x402-foundation/x402/go/v2/extensions/paymentidentifier"

	"github.com/jvelie/402-main-street/internal/bank"
)

// Groups of customers. A shop has to make everybody in the first group happy before it can open.
const (
	Ordinary = "An ordinary day"
	Trouble  = "Something goes wrong"
	BadLuck  = "Bad luck"
	Extra    = "Extra"
)

// Where x402 itself asks shops for what our customers expect.
const (
	specs = "https://github.com/x402-foundation/x402/blob/main/specs/"
	docs  = "https://docs.x402.org/"
)

// All lists the customers in the order they visit. They are all honest, some of them just have a bad day.
var All = []Customer{
	{
		ID: "menu", Group: Ordinary, Name: "Reads the menu",
		Story: "Looks at the menu, which is free.",
		Wants: "the menu",
		visit: func(t *trip) error {
			a := t.get("reads the menu", "/menu", nil, nil)
			if a.status != http.StatusOK {
				return fmt.Errorf("got %s instead of the menu", a)
			}
			var menu []string
			if err := json.Unmarshal(a.body, &menu); err != nil || !slices.Contains(menu, "joke") || !slices.Contains(menu, "poem") {
				return fmt.Errorf("the menu isn't a list with a joke and a poem: %.80s", a.body)
			}
			return nil
		},
	},
	{
		ID: "price", Group: Ordinary, Name: "Asks the price",
		Story: "Orders a joke without paying.",
		Wants: "to be told that it costs one cent, and where to pay",
		Rule:  specs + "transports-v2/http.md",
		visit: func(t *trip) error {
			a := t.order("joke", nil)
			if _, err := t.read(a); err != nil {
				return err
			}
			if a.public() {
				return errors.New("Cache-Control lets others on the way keep the price notice, and give it to somebody else")
			}
			return nil
		},
	},
	{
		ID: "buy", Group: Ordinary, Name: "Buys a joke",
		Story: "Pays one cent for a joke.",
		Wants: "the joke, for one cent",
		Rule:  docs + "guides/testing-your-x402-resource",
		visit: func(t *trip) error {
			payment, err := t.sign("joke")
			if err != nil {
				return err
			}
			return t.fair("joke", t.order("joke", payment))
		},
	},
	{
		ID: "receipt", Group: Ordinary, Name: "Keeps the receipts",
		Story: "Buys a poem, and a joke while the shop is still busy with the poem. Then compares both receipts with the bank statement.",
		Wants: "the poem and the joke, for one cent each, and a receipt for each payment",
		Rule:  docs + "guides/testing-your-x402-resource",
		visit: func(t *trip) error {
			first, err := t.sign("poem")
			if err != nil {
				return err
			}
			price, err := t.priceOf("joke")
			if err != nil {
				return err
			}
			second, err := t.wallet.sign(t, price, "")
			if err != nil {
				return err
			}
			var joke answer
			poem := t.orderAndMeanwhile("poem", first, func() { joke = t.order("joke", second) })
			paid := t.charges(2)
			if err := errors.Join(poem.check("poem"), joke.check("joke")); err != nil {
				return fmt.Errorf("paid %d times, but %w", paid, err)
			}
			if paid != 2 {
				return fmt.Errorf("got the poem and the joke, but paid %d times", paid)
			}
			if err := errors.Join(t.compare(poem, first), t.compare(joke, second)); err != nil {
				return err
			}
			if poem.public() || joke.public() {
				return errors.New("Cache-Control lets others on the way keep the goods, and give them away for free")
			}
			return nil
		},
	},

	{
		ID: "broken", Group: Trouble, Name: "Orders the song",
		Story: "The song machine is broken, so the shop's own code fails.",
		Wants: "to be told, and to keep the cent",
		Rule:  specs + "schemes/exact/scheme_exact.md",
		visit: func(t *trip) error {
			payment, err := t.sign("song")
			if err != nil {
				return err
			}
			a := t.order("song", payment)
			return t.turnedAway(a, a.status >= 500, "an error from the shop (500)")
		},
	},
	{
		ID: "wrong", Group: Trouble, Name: "Orders soup",
		Story: "Soup is not on the menu.",
		Wants: "to be told, and to keep the cent",
		Rule:  specs + "schemes/exact/scheme_exact.md",
		visit: func(t *trip) error {
			a := t.order("soup", nil)
			if a.status == http.StatusPaymentRequired { // this shop looks at the order after the payment
				payment, err := t.pay("soup", a)
				if err != nil {
					return err
				}
				a = t.order("soup", payment)
			}
			ok := a.status >= 400 && a.status < 500 && a.status != http.StatusPaymentRequired
			return t.turnedAway(a, ok, "to hear that soup isn't on the menu (400)")
		},
	},
	{
		ID: "oldprice", Group: Trouble, Name: "Pays yesterday's price",
		Story: "The joke was half a cent yesterday, and the customer still pays that.",
		Wants: "to hear the new price, and to keep the money",
		Rule:  docs + "guides/testing-your-x402-resource",
		visit: func(t *trip) error {
			today, err := t.priceOf("joke")
			if err != nil {
				return err
			}
			payment, err := t.signFor("joke", today.changed("5000", t.shop.PayTo), "")
			if err != nil {
				return err
			}
			a := t.order("joke", payment)
			return t.turnedAway(a, a.status == http.StatusPaymentRequired, "to hear the new price (402)")
		},
	},
	{
		ID: "refused", Group: Trouble, Name: "Can't pay after all",
		Story: "The payment looks good, but the money is gone by the time the shop collects it. Later there is money again, and the customer comes back with the same payment.",
		Wants: "to be told that the payment failed, and the joke for one cent when there is money",
		Rule:  docs + "guides/testing-your-x402-resource",
		visit: func(t *trip) error {
			price, err := t.priceOf("joke")
			if err != nil {
				return err
			}
			payment, err := t.signFor("joke", price, paymentidentifier.GeneratePaymentID(""))
			if err != nil {
				return err
			}
			t.trouble(bank.Trouble{Broke: true})
			a := t.order("joke", payment)
			if err := t.turnedAway(a, a.status >= 400, "to hear that the payment failed"); err != nil {
				return err
			}
			if receipt, err := a.receipt(); err == nil && receipt.Success {
				return errors.New("the payment failed, but the receipt says that it worked")
			}

			t.trouble(bank.Trouble{})
			t.bank.OpenAccount(t.wallet.address, t.hear)
			t.note("customer", "has money again")
			if err := t.fair("joke", t.comeBack("joke", payment)); err != nil {
				return fmt.Errorf("there is money again, but the customer %w", err)
			}
			return nil
		},
	},
	{
		ID: "friends", Group: Trouble, Name: "Shares a payment with a friend",
		Story: "Two friends think that one payment is enough for both. One orders a poem, and while the shop is busy with it, the other one orders a joke. The line between the shop and the bank is bad, too.",
		Wants: "the shop to notice, because two things don't cost one cent",
		Rule:  docs + "guides/testing-your-x402-resource",
		visit: func(t *trip) error {
			payment, err := t.sign("poem")
			if err != nil {
				return err
			}
			t.trouble(bank.Trouble{BadLine: true, Blunt: true})
			var joke answer
			poem := t.orderAndMeanwhile("poem", payment, func() { joke = t.order("joke", payment) })
			if joke.has("joke") && poem.has("poem") {
				return errors.New("got the joke and the poem for one cent")
			}
			return nil
		},
	},
	{
		ID: "closed", Group: Trouble, Name: "Comes while the bank is closed",
		Story: "The bank can't check the payment. When it opens again, the customer comes back with the same payment.",
		Wants: "to be told, and the joke for one cent when the bank is open",
		visit: func(t *trip) error {
			payment, err := t.sign("joke")
			if err != nil {
				return err
			}
			t.trouble(bank.Trouble{Closed: true})
			a := t.order("joke", payment)
			if err := t.turnedAway(a, a.status >= 400, "to hear that the shop can't sell right now"); err != nil {
				return err
			}

			t.trouble(bank.Trouble{})
			t.note("bank", "opens again")
			if err := t.fair("joke", t.comeBack("joke", payment)); err != nil {
				return fmt.Errorf("the bank is open again, but the customer %w", err)
			}
			return nil
		},
	},

	{
		ID: "double", Group: BadLuck, Name: "Clicks twice",
		Story: "Sends the same order with the same payment two times at once.",
		Wants: "the poem, for one cent",
		Rule:  docs + "guides/testing-your-x402-resource",
		visit: func(t *trip) error {
			payment, err := t.sign("poem")
			if err != nil {
				return err
			}
			var both [2]answer
			var clicks sync.WaitGroup
			for i := range both {
				clicks.Go(func() { both[i] = t.order("poem", payment) })
			}
			clicks.Wait()
			if both[0].has("poem") {
				return t.fair("poem", both[0])
			}
			return t.fair("poem", both[1])
		},
	},
	{
		ID: "dropped", Group: BadLuck, Name: "Loses the connection while waiting",
		Story: "The connection breaks before the poem is finished. The customer's program is a simple one: it comes right back with the same payment, and doesn't send back what else was on the price notice.",
		Wants: "the poem, for one cent",
		Rule:  docs + "core-concepts/client-server",
		visit: func(t *trip) error {
			price, err := t.priceOf("poem")
			if err != nil {
				return err
			}
			payment, err := t.signFor("poem", price.bare(), "")
			if err != nil {
				return err
			}
			if a := t.get("orders the poem, with a payment", "/buy?item=poem", payment, whileMaking); a.status != 0 {
				return t.fair("poem", a) // the shop was faster than the bad luck
			}
			return t.fair("poem", t.comeBack("poem", payment))
		},
	},
	{
		ID: "dropped-late", Group: BadLuck, Name: "Loses the connection while paying",
		Story: "The connection breaks when the money has moved, but the joke hasn't. A little later, the customer comes back with the same payment.",
		Wants: "the joke, for one cent",
		Rule:  docs + "core-concepts/client-server",
		visit: func(t *trip) error {
			payment, err := t.sign("joke")
			if err != nil {
				return err
			}
			t.trouble(bank.Trouble{Takes: 1500 * time.Millisecond})
			if a := t.get("orders the joke, with a payment", "/buy?item=joke", payment, whilePaying); a.status != 0 {
				return t.fair("joke", a)
			}
			t.until(func(t *trip) bool { return t.passed("settle", time.Second) })
			return t.fair("joke", t.comeBack("joke", payment))
		},
	},
	{
		ID: "restarted", Group: BadLuck, Name: "Starts all over",
		Story: "The connection breaks, and the customer's program starts all over. It signs a new payment for the same order number.",
		Wants: "the poem, for one cent",
		Rule:  docs + "extensions/payment-identifier",
		visit: func(t *trip) error {
			price, err := t.priceOf("poem")
			if err != nil {
				return err
			}
			first, err := t.signFor("poem", price, paymentidentifier.GeneratePaymentID(""))
			if err != nil {
				return err
			}
			if a := t.get("orders the poem, with a payment", "/buy?item=poem", first, whileMaking); a.status != 0 {
				return t.fair("poem", a)
			}
			if price, err = t.priceOf("poem"); err != nil {
				return err
			}
			second, err := t.wallet.sign(t, price, first.number)
			if err != nil {
				return err
			}
			return t.fair("poem", t.patiently("orders the poem again, with a new payment for the same order number", "poem", second))
		},
	},
	{
		ID: "slow", Group: BadLuck, Name: "Has a slow payment",
		Story: "The bank needs six seconds to confirm the payment.",
		Wants: "the joke and the receipt, for one cent",
		visit: func(t *trip) error {
			payment, err := t.sign("joke")
			if err != nil {
				return err
			}
			t.trouble(bank.Trouble{Takes: 6 * time.Second})
			a := t.order("joke", payment)
			if err := t.fair("joke", a); err != nil {
				return err
			}
			return t.compare(a, payment)
		},
	},
	{
		ID: "pending", Group: BadLuck, Name: "Has a payment that is still on its way",
		Story: "The bank first answers that the payment is pending. If the shop asks again, it is there.",
		Wants: "the joke, for one cent",
		Rule:  specs + "x402-specification-v2.md#9-error-handling",
		visit: func(t *trip) error {
			payment, err := t.sign("joke")
			if err != nil {
				return err
			}
			t.trouble(bank.Trouble{Pending: true, Blunt: true})
			a := t.order("joke", payment)
			if !a.has("joke") {
				a = t.comeBack("joke", payment)
			}
			return t.fair("joke", a)
		},
	},
	{
		ID: "lost", Group: BadLuck, Name: "Pays, but the shop never hears of it",
		Story: "The bank takes the money, but the line to the shop breaks before it can say so. Another time, it says that the payment is still on its way, and when the shop asks again, that it is used up.",
		Wants: "the joke, for one cent",
		Rule:  docs + "core-concepts/client-server",
		visit: func(t *trip) error {
			for _, trouble := range []bank.Trouble{
				{BadLine: true, Blunt: true},
				{Pending: true, Offices: true, Blunt: true},
				{Pending: true, Offices: true},
			} {
				payment, err := t.sign("joke")
				if err != nil {
					return err
				}
				t.trouble(trouble)
				a := t.order("joke", payment)
				if !a.has("joke") {
					a = t.comeBack("joke", payment)
				}
				if err := t.fair("joke", a); err != nil {
					return err
				}
			}
			return nil
		},
	},

	{
		ID: "web", Group: Extra, Name: "Shops from a web page",
		Story: "Reads the menu and buys a joke with JavaScript on another website, where the browser hides everything the shop doesn't allow.",
		Wants: "the joke and the receipt, for one cent",
		Rule:  specs + "transports-v2/http.md#browser-clients",
		visit: func(t *trip) error {
			t.origin = "https://customer.example"
			if err := t.get("reads the menu", "/menu", nil, nil).shows(t.origin, ""); err != nil {
				return fmt.Errorf("can't see the menu: %w", err)
			}
			ask := t.order("joke", nil)
			price, err := t.read(ask)
			if err != nil {
				return err
			}
			if err := ask.shows(t.origin, price.noticeHeader()); err != nil {
				return fmt.Errorf("can't see the price: %w", err)
			}
			payment, err := t.pay("joke", ask)
			if err != nil {
				return err
			}
			if err := t.preflight("/buy?item=joke", payment.header); err != nil {
				return fmt.Errorf("the browser won't send the payment: %w", err)
			}
			a := t.order("joke", payment)
			if err := t.fair("joke", a); err != nil {
				return err
			}
			if err := a.shows(t.origin, price.receiptHeader()); err != nil {
				return fmt.Errorf("can't see the receipt: %w", err)
			}
			return nil
		},
	},
}

// Find returns the customer with an ID, or the inspector.
func Find(id string) (Customer, bool) {
	for _, c := range append(slices.Clone(All), Inspector) {
		if c.ID == id {
			return c, true
		}
	}
	return Customer{}, false
}

// shows checks that a browser would let a page on another website see an answer and one of its headers.
func (a answer) shows(origin, header string) error {
	if allowed := a.head.Get("Access-Control-Allow-Origin"); allowed != "*" && allowed != origin {
		return fmt.Errorf("Access-Control-Allow-Origin is %q", allowed)
	}
	if header != "" && !lists(a.head, "Access-Control-Expose-Headers", header) {
		return fmt.Errorf("Access-Control-Expose-Headers doesn't name %s", header)
	}
	return nil
}

// lists tells whether a comma-separated header names something, or everything.
func lists(head http.Header, name, want string) bool {
	for _, one := range strings.Split(strings.Join(head.Values(name), ","), ",") {
		if one = strings.TrimSpace(one); one == "*" || strings.EqualFold(one, want) {
			return true
		}
	}
	return false
}
