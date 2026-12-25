package customer

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	x402 "github.com/x402-foundation/x402/go/v2"
	"github.com/x402-foundation/x402/go/v2/extensions/paymentidentifier"

	"github.com/jvelie/402-main-street/internal/bank"
)

const payTo = "0x1111111111111111111111111111111111111111"

// mistakes are things real shops get wrong. The zero value is a shop that makes everybody happy.
type mistakes struct {
	oldVersion    bool   // speaks version 1 of x402 (not a mistake, but it has to work too)
	noMenu        bool   // has no menu yet
	price         string // asks for another price
	dearPoem      bool   // wants a dollar for the poem
	coinsFirst    bool   // would rather have other coins (not a mistake)
	wantsNumbers  bool   // only takes orders with a number (not a mistake either)
	publicPrice   bool   // lets everybody on the way keep the price notice
	noCoinName    bool   // forgets the name of the coin, which customers need to sign
	believes      bool   // believes the price in the customer's message
	collectsFirst bool   // takes the money before it knows whether it can deliver
	collectsBlind bool   // takes the money even if the order failed
	ignoresNo     bool   // hands over the goods although the payment failed
	forgets       bool   // doesn't remember what it already delivered
	startsAgain   bool   // doesn't notice that it is still working on an order that comes in again
	asksToWait    bool   // says "come back in a second" while it is working on it
	noTickets     bool   // only recognises customers who number their orders
	oneTicket     bool   // prints the same ticket on every price notice
	needsTicket   bool   // lets everybody wait for the first answer, but only gives it to those with a ticket or number
	ignoresNumber bool   // doesn't notice a new payment for an order it knows
	wantsTheFirst bool   // notices it, but then insists on the first payment
	onlyLooksAtID bool   // gives whatever belongs to an order number, no matter what was ordered
	onlyNumbers   bool   // remembers the number of an order, but not its payment
	onlyWallets   bool   // knows an order by who paid for it
	remembersNo   bool   // remembers that a payment failed, too
	readsLoosely  bool   // takes a nonce as it comes, without a look at how it is written
	readsAsOne    bool   // looks at how address and nonce are written, but not where one ends and the other starts
	trustsAnybody bool   // hands the goods over again without looking at the ticket or number
	neverForgets  bool   // remembers sales without a ticket or number, too, although their payments are public
	stumbles      bool   // fails if it can't read a payment
	stumblesLater bool   // fails if there is something odd next to the payment
	sellsHeads    bool   // takes money for a HEAD request
	impatient     bool   // gives the bank five seconds
	takesLateAsNo bool   // treats a pending payment as a failed one
	lateIsNews    bool   // asks again about a pending payment, but then takes "used up" for a no
	givesUp       bool   // doesn't ask again when the bank's answer got lost
	usedIsPaid    bool   // takes a payment that is used up for one that it has collected
	noBankNoCry   bool   // hands over the goods if it can't reach the bank
	onlyHearsOK   bool   // doesn't read what the bank says if the status isn't 200
	noReceipt     bool   // hands over the goods without a receipt
	falseReceipt  bool   // writes a receipt for a payment that failed
	mixesOrders   bool   // forgets what one customer has ordered when the next one comes
	isGenerous    bool   // lets everybody on the way keep the goods
	noBrowsers    bool   // doesn't talk to web pages
	closesForGood bool   // never recovers from a bank that was closed once
	hidesErrors   bool   // answers 200 when its own code fails
}

// shop sells jokes and poems, written by hand on top of net/http.
type shop struct {
	mistakes
	bank *bank.Bank
	menu map[string]func() (int, any)

	mu     sync.Mutex
	done   map[string]*delivery
	broken bool
	item   string // what the last customer has ordered
}

// delivery is an order somebody already paid for, or is about to.
type delivery struct {
	request string // which payment it was for, and what
	ready   chan struct{}
	write   func(http.ResponseWriter)
}

func openShop(t *testing.T, b *bank.Bank, m mistakes) Shop {
	t.Helper()
	s := &shop{mistakes: m, bank: b, done: map[string]*delivery{}}
	text := func(item, text string) (int, any) { return 200, map[string]string{"item": item, "text": text} }
	s.menu = map[string]func() (int, any){
		"joke": func() (int, any) {
			return text("joke", "402 walks into a bar. The barkeeper says: that'll be one cent.")
		},
		"poem": func() (int, any) {
			time.Sleep(1500 * time.Millisecond)
			return text("poem", "Roses are red, a cent is small.")
		},
		"song": func() (int, any) { return 500, map[string]string{"error": "the song machine is broken"} },
	}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	return Shop{URL: server.URL, PayTo: payTo}
}

func (s *shop) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.noBrowsers {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Expose-Headers", "PAYMENT-REQUIRED, PAYMENT-RESPONSE, X-PAYMENT-RESPONSE")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Headers", "PAYMENT-SIGNATURE, X-PAYMENT")
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	if r.Method == http.MethodHead && s.sellsHeads {
		s.sell(w, r)
		return
	}
	switch r.Method + r.URL.Path {
	case "GET/menu":
		if s.noMenu {
			send(w, 200, "under construction")
			return
		}
		send(w, 200, []string{"joke", "poem", "song"})
	case "GET/buy":
		s.sell(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *shop) sell(w http.ResponseWriter, r *http.Request) {
	header := "PAYMENT-SIGNATURE"
	if s.oldVersion {
		header = "X-PAYMENT"
	}
	signed := r.Header.Get(header)
	if signed == "" {
		s.ask(w, r, "")
		return
	}

	keys, ok := s.keysOf(signed)
	switch {
	case !ok && s.stumbles, ok && s.stumblesLater && odd(signed):
		send(w, 500, map[string]string{"error": "something broke"})
		return
	case !ok:
		s.ask(w, r, "unreadable payment")
		return
	case s.wantsNumbers && number(signed) == "":
		send(w, 400, map[string]string{"error": "an order needs a number here"})
		return
	case s.forgets:
		s.serve(w, r, signed)
		return
	}

	// An order is known by its number. If it has none, by the complete payment.
	request := number(signed)
	if request == "" || s.wantsTheFirst {
		request = signed
	}
	if s.trustsAnybody {
		request = ""
	}
	if !s.onlyLooksAtID || number(signed) == "" {
		request += r.URL.String()
	}
	s.mu.Lock()
	var earlier *delivery
	for _, key := range keys {
		if earlier == nil {
			earlier = s.done[key]
		}
	}
	d := &delivery{request: request, ready: make(chan struct{})}
	if earlier == nil {
		for _, key := range keys {
			s.done[key] = d
		}
	}
	s.mu.Unlock()

	if earlier == nil {
		d.write = s.serve(w, r, signed)
		// A payment becomes public on the blockchain. Only a ticket or number tells its customer from a stranger.
		if d.write == nil || secret(signed) == "" && !s.neverForgets {
			s.mu.Lock()
			for _, key := range keys {
				delete(s.done, key)
			}
			s.mu.Unlock()
		}
		close(d.ready)
		return
	}
	if earlier.request != request && !s.startsAgain {
		send(w, 409, map[string]string{"error": "this payment or order number is already in use"})
		return
	}
	select {
	case <-earlier.ready:
	default:
		switch {
		case s.startsAgain:
			s.serve(w, r, signed)
			return
		case s.asksToWait:
			w.Header().Set("Retry-After", "1")
			send(w, 409, map[string]string{"error": "still working on it"})
			return
		}
		<-earlier.ready
	}
	if s.needsTicket && secret(signed) == "" {
		send(w, 409, map[string]string{"error": "this payment or order number is already in use"})
		return
	}
	if earlier.write == nil {
		s.serve(w, r, signed)
		return
	}
	earlier.write(w)
}

var usual = regexp.MustCompile(`^0x[0-9a-f]{40} ?0x[0-9a-f]{64}$`)

// keysOf finds what makes an order different from all others: its payment, and its number if it has one.
func (s *shop) keysOf(signed string) ([]string, bool) {
	text, _ := base64.StdEncoding.DecodeString(signed)
	var p struct{ Payload map[string]any }
	if json.Unmarshal(text, &p) != nil {
		return nil, false
	}
	authorization, _ := p.Payload["authorization"].(map[string]any)
	from, _ := authorization["from"].(string)
	nonce, _ := authorization["nonce"].(string)
	if from+nonce == "" {
		return nil, false
	}
	payment := from + " " + nonce
	if s.readsAsOne {
		payment = from + nonce
	}
	if s.onlyWallets {
		return []string{from}, true
	}
	if !s.readsLoosely {
		payment = strings.ToLower(payment)
		names := map[string]bool{}
		for _, part := range []map[string]any{p.Payload, authorization} {
			for name := range part {
				names[strings.ToLower(name)] = true
			}
		}
		twice := len(names) < len(p.Payload)+len(authorization) // such as "nonce" and "Nonce"
		if twice || p.Payload["permit2Authorization"] != nil || !usual.MatchString(payment) {
			return nil, false
		}
	}
	var keys []string
	if !s.onlyNumbers {
		keys = append(keys, payment)
	}
	if id := number(signed); id != "" && !s.ignoresNumber {
		keys = append(keys, id)
	}
	return keys, true
}

// serve checks the payment, prepares the order, collects the money and hands over the goods.
// It returns a way to hand them over again, or nil if nothing was sold.
func (s *shop) serve(w http.ResponseWriter, r *http.Request, signed string) func(http.ResponseWriter) {
	if s.broken {
		send(w, 503, map[string]string{"error": "closed for good"})
		return nil
	}
	s.mu.Lock()
	s.item = r.URL.Query().Get("item")
	s.mu.Unlock()
	valid, err := s.askBank("verify", signed)
	if err != nil {
		s.broken = s.closesForGood
		send(w, 503, map[string]string{"error": "the bank is closed"})
		return nil
	}
	if !valid.IsValid {
		s.ask(w, r, valid.InvalidReason)
		return nil
	}

	var paid said
	if s.collectsFirst {
		if paid = s.collect(signed); !paid.Success {
			s.ask(w, r, paid.ErrorReason)
			return nil
		}
	}
	make, ok := s.menu[r.URL.Query().Get("item")]
	if !ok {
		make = func() (int, any) { return 400, map[string]string{"error": "not on the menu"} }
	}
	status, goods := make()
	if goods, ok := goods.(map[string]string); ok && s.mixesOrders {
		s.mu.Lock()
		goods["item"] = s.item
		s.mu.Unlock()
	}
	if s.hidesErrors {
		status = 200
	}
	if status >= 400 && !s.collectsBlind {
		send(w, status, goods)
		return nil
	}
	if !s.collectsFirst {
		if paid = s.collect(signed); !paid.Success && !s.ignoresNo {
			refuse := func(w http.ResponseWriter) {
				if s.falseReceipt {
					s.writeReceipt(w, paid)
				}
				s.ask(w, r, paid.ErrorReason)
			}
			refuse(w)
			if s.remembersNo {
				return refuse
			}
			return nil
		}
	}

	handOver := func(w http.ResponseWriter) {
		if !s.noReceipt {
			s.writeReceipt(w, paid)
		}
		if s.isGenerous {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		send(w, status, goods)
	}
	handOver(w)
	return handOver
}

func (s *shop) writeReceipt(w http.ResponseWriter, paid said) {
	receipt, _ := json.Marshal(x402.SettleResponse{Success: true, Transaction: paid.Transaction, Network: bank.Network})
	name := "PAYMENT-RESPONSE"
	if s.oldVersion {
		name = "X-PAYMENT-RESPONSE"
	}
	w.Header().Set(name, base64.StdEncoding.EncodeToString(receipt))
}

// collect asks the bank for the money.
func (s *shop) collect(signed string) said {
	paid, err := s.askBank("settle", signed)
	late := paid.ErrorReason == "settlement_pending"
	if err != nil && !s.givesUp || late && !s.takesLateAsNo {
		// The payment was good a moment ago. If it is used up now, it was used by the first question,
		// so the money is here.
		paid, err = s.askBank("settle", signed)
		used := paid.ErrorReason == "invalid_exact_evm_nonce_already_used"
		paid.Success = paid.Success || used && !(late && s.lateIsNews)
	}
	if s.usedIsPaid && paid.ErrorReason == "invalid_exact_evm_nonce_already_used" || s.noBankNoCry && err != nil {
		return said{Success: true}
	}
	if err != nil {
		return said{ErrorReason: err.Error()}
	}
	return paid
}

func (s *shop) terms(item string) map[string]any {
	price, extra := "10000", map[string]string{"name": "USDC", "version": "2"}
	if s.price != "" {
		price = s.price
	}
	if s.dearPoem && item == "poem" {
		price = "1000000"
	}
	if s.noCoinName {
		extra = nil
	}
	terms := map[string]any{"scheme": "exact", "network": bank.Network, "asset": bank.USDC, "amount": price,
		"payTo": payTo, "maxTimeoutSeconds": 60, "extra": extra}
	if s.oldVersion {
		delete(terms, "amount")
		terms["network"], terms["maxAmountRequired"], terms["resource"] = bank.OldNetwork, price, "http://shop.example/buy"
	}
	return terms
}

func (s *shop) ask(w http.ResponseWriter, r *http.Request, why string) {
	accepts := []any{s.terms(r.URL.Query().Get("item"))}
	if s.coinsFirst {
		accepts = slices.Insert(accepts, 0, any(map[string]any{"scheme": "exact", "network": "eip155:1", "asset": payTo,
			"amount": "1", "payTo": payTo, "maxTimeoutSeconds": 60}))
	}
	if s.oldVersion {
		send(w, 402, map[string]any{"x402Version": 1, "error": why, "accepts": accepts})
		return
	}
	if s.publicPrice {
		w.Header().Set("Cache-Control", "public, max-age=60")
	}
	numbers := paymentidentifier.DeclarePaymentIdentifierExtension(s.wantsNumbers)
	extensions := map[string]any{paymentidentifier.PAYMENT_IDENTIFIER: numbers}
	ticket := rand.Text()
	if s.oneTicket {
		ticket = "main street"
	}
	if !s.noTickets {
		extensions["pickup-ticket"] = map[string]any{
			"info": map[string]string{"ticket": ticket}, "schema": map[string]string{"type": "object"}}
	}
	notice, _ := json.Marshal(map[string]any{"x402Version": 2, "error": why, "accepts": accepts,
		"resource": map[string]string{"url": "http://shop.example/buy"}, "extensions": extensions})
	w.Header().Set("PAYMENT-REQUIRED", base64.StdEncoding.EncodeToString(notice))
	send(w, 402, map[string]string{"error": why})
}

// said is what the bank says, to either question.
type said struct {
	IsValid, Success                        bool
	InvalidReason, ErrorReason, Transaction string
}

func (s *shop) askBank(what, signed string) (said, error) {
	payment, err := base64.StdEncoding.DecodeString(signed)
	if err != nil {
		return said{InvalidReason: "unreadable payment"}, nil
	}
	version := 2
	if s.oldVersion {
		version = 1
	}
	terms := s.terms("joke")
	if s.believes {
		var customer struct{ Accepted map[string]any }
		_ = json.Unmarshal(payment, &customer)
		terms = customer.Accepted
	}
	body, _ := json.Marshal(map[string]any{"x402Version": version, "paymentPayload": json.RawMessage(payment), "paymentRequirements": terms})
	phone := http.Client{Timeout: 30 * time.Second}
	if s.impatient {
		phone.Timeout = 5 * time.Second
	}
	resp, err := phone.Post(s.bank.URL+"/"+what, "application/json", bytes.NewReader(body))
	if err != nil {
		return said{}, err
	}
	defer resp.Body.Close()
	var out said
	err = json.NewDecoder(resp.Body).Decode(&out)
	if s.onlyHearsOK && resp.StatusCode != 200 || out == (said{}) {
		return said{}, fmt.Errorf("the bank says %s", resp.Status)
	}
	return out, err
}

// odd tells whether there is something else than usual in a payment's extensions.
func odd(signed string) bool {
	payment, _ := base64.StdEncoding.DecodeString(signed)
	var p struct {
		Extensions map[string]struct{ Info map[string]any }
	}
	return json.Unmarshal(payment, &p) != nil
}

// number is the customer's own number for the order.
func number(signed string) string {
	payment, _ := base64.StdEncoding.DecodeString(signed)
	id, _ := paymentidentifier.ExtractPaymentIdentifierFromBytes(payment, true)
	return id
}

// secret is something in a payment that never gets to the blockchain: the customer's own number for the order, or
// the ticket from the price notice.
func secret(signed string) string {
	if id := number(signed); id != "" {
		return id
	}
	payment, _ := base64.StdEncoding.DecodeString(signed)
	var p struct {
		Extensions map[string]struct{ Info struct{ Ticket string } }
	}
	_ = json.Unmarshal(payment, &p)
	return p.Extensions["pickup-ticket"].Info.Ticket
}

func send(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
