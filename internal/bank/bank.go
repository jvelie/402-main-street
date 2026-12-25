// Package bank is the pretend payment provider at the end of the street. x402 calls it a facilitator.
//
// Everything that judges a payment is the official x402 code. Only the blockchain underneath is
// pretend, which is what lets a customer have an exactly timed piece of bad luck, for free.
package bank

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"
	x402 "github.com/x402-foundation/x402/go/v2"
	"github.com/x402-foundation/x402/go/v2/mechanisms/evm"
	exact "github.com/x402-foundation/x402/go/v2/mechanisms/evm/exact/facilitator"
	exactv1 "github.com/x402-foundation/x402/go/v2/mechanisms/evm/exact/v1/facilitator"
)

// Trouble is what goes wrong at the bank for one customer. The zero value is an ordinary day.
type Trouble struct {
	Closed    bool          // the bank answers 503
	Broke     bool          // the customer's money is gone by the time the shop collects it
	Cancelled bool          // the customer cancels the payment on the blockchain before the shop collects it
	Takes     time.Duration // how long a payment takes to be confirmed
	Pending   bool          // the first confirmation is late, so the bank first answers settlement_pending
	BadLine   bool          // the first answer about collecting the money gets lost, the second arrives, and so on
	Blunt     bool          // the bank says no with status 400, like Coinbase's, and not with 200, like x402's example
	Generous  bool          // the bank overlooks small mistakes in a payment, like some real ones do
	Offices   bool          // every second question goes to an office that doesn't know what is on its way at the other
}

// Call is one question a shop asked the bank.
type Call struct {
	What   string // verify or settle
	Answer string
}

// Bank is an open bank.
type Bank struct {
	URL string // what a shop gets as FACILITATOR_URL

	chain   *chain
	offices [2]provider
	server  *http.Server

	mu       sync.Mutex
	watchers map[common.Address]func(Call)
	settled  map[common.Address]int // answers about collecting the money
}

// provider is the part of the official facilitator the bank uses.
type provider interface {
	GetSupported() x402.SupportedResponse
	Verify(ctx context.Context, payload, requirements []byte) (*x402.VerifyResponse, error)
	Settle(ctx context.Context, payload, requirements []byte) (*x402.SettleResponse, error)
}

func newOffice(money *chain) provider {
	return x402.Newx402Facilitator().
		Register([]x402.Network{Network}, exact.NewExactEvmScheme(money, nil)).
		RegisterV1([]x402.Network{OldNetwork}, exactv1.NewExactEvmSchemeV1(money, nil))
}

// Open opens a bank on a free local port.
func Open() (*Bank, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	money := newChain()
	b := &Bank{
		// Real providers often live under a path. A shop that drops it should find out here.
		URL:      "http://" + listener.Addr().String() + "/facilitator",
		chain:    money,
		watchers: map[common.Address]func(Call){},
		settled:  map[common.Address]int{},
		offices:  [2]provider{newOffice(money), newOffice(money)},
	}
	desk := http.NewServeMux()
	desk.HandleFunc("GET /facilitator/supported", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, b.offices[0].GetSupported())
	})
	desk.HandleFunc("POST /facilitator/verify", b.desk("verify", verify))
	desk.HandleFunc("POST /facilitator/settle", b.desk("settle", settle))
	b.server = &http.Server{Handler: desk, ReadHeaderTimeout: 10 * time.Second}
	go b.server.Serve(listener)
	return b, nil
}

// Close closes the bank for good.
func (b *Bank) Close() error { return b.server.Close() }

// OpenAccount gives a customer one pretend dollar. If watch is set, it hears every question that
// shops ask about the customer, before the shop hears the answer.
func (b *Bank) OpenAccount(payer common.Address, watch func(Call)) {
	b.mu.Lock()
	b.watchers[payer] = watch
	b.mu.Unlock()
	b.chain.mu.Lock()
	defer b.chain.mu.Unlock()
	b.chain.balances[payer] = big.NewInt(1_000_000)
}

// Trouble sets what goes wrong for a customer from now on. Other customers don't notice.
func (b *Bank) Trouble(payer common.Address, t Trouble) {
	b.chain.mu.Lock()
	defer b.chain.mu.Unlock()
	b.chain.troubles[payer] = t
}

// Statement lists the payments a customer has made.
func (b *Bank) Statement(payer common.Address) []Transfer {
	b.chain.mu.Lock()
	defer b.chain.mu.Unlock()
	var list []Transfer
	for _, t := range b.chain.transfers {
		if t.From == payer {
			list = append(list, t)
		}
	}
	return list
}

// question is the body of a verify or settle request.
type question struct {
	Version      int             `json:"x402Version"`
	Payload      json.RawMessage `json:"paymentPayload"`
	Requirements json.RawMessage `json:"paymentRequirements"`
}

// check tells what is wrong with a question. Real banks don't answer those, either.
func (q question) check(contentType string) string {
	var payment struct{ X402Version int }
	_ = json.Unmarshal(q.Payload, &payment)
	switch kind, _, _ := mime.ParseMediaType(contentType); {
	case kind != "application/json":
		return "the Content-Type has to be application/json"
	case len(q.Payload) == 0 || len(q.Requirements) == 0:
		return "paymentPayload or paymentRequirements is missing"
	case q.Version == 0 || q.Version != payment.X402Version:
		return "x402Version has to be there, and the same as in paymentPayload"
	}
	return ""
}

// authorization finds the signed payment, for both versions of the protocol.
func (q question) authorization() authorization {
	var p struct {
		Payload struct {
			Authorization struct{ From, Nonce string }
		}
	}
	_ = json.Unmarshal(q.Payload, &p)
	return authorization{common.HexToAddress(p.Payload.Authorization.From), common.HexToHash(p.Payload.Authorization.Nonce)}
}

func (q question) network() x402.Network {
	var r struct{ Network x402.Network }
	_ = json.Unmarshal(q.Requirements, &r)
	return r.Network
}

// desk reads a question, applies the customer's trouble, and tells the customer what is answered.
func (b *Bank) desk(what string, answer func(context.Context, provider, question) (yes bool, body any, summary string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var q question
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&q); err != nil {
			reply(w, http.StatusBadRequest, map[string]string{"error": "the request body is not JSON"})
			return
		}
		payment := q.authorization()
		payer := payment.payer
		note := func(said string) {
			b.mu.Lock()
			watch := b.watchers[payer]
			b.mu.Unlock()
			if watch != nil {
				watch(Call{What: what, Answer: said})
			}
		}
		if wrong := q.check(r.Header.Get("Content-Type")); wrong != "" {
			note("400, " + wrong)
			reply(w, http.StatusBadRequest, map[string]string{"error": wrong})
			return
		}
		b.chain.mu.Lock()
		trouble := b.chain.troubles[payer]
		if trouble.Cancelled && what == "settle" {
			b.chain.spent[payment] = true
		}
		b.chain.mu.Unlock()
		if trouble.Closed {
			note("503, the bank is closed")
			reply(w, http.StatusServiceUnavailable, map[string]string{"error": "the bank is closed"})
			return
		}
		if trouble.Generous {
			q.Payload = tidy(q.Payload)
		}

		// A payment that is on its way doesn't stop because the shop hangs up.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
		defer cancel()
		office := b.offices[0]
		if trouble.Offices {
			b.mu.Lock()
			office = b.offices[b.settled[payer]%2]
			b.mu.Unlock()
		}
		yes, body, summary := answer(ctx, office, q)
		status := http.StatusOK
		if !yes && trouble.Blunt {
			status = http.StatusBadRequest
		}

		if what == "settle" {
			b.mu.Lock()
			b.settled[payer]++
			lost := trouble.BadLine && b.settled[payer]%2 == 1
			b.mu.Unlock()
			if lost {
				note(summary + ", but the line breaks before the shop hears it")
				hangUp(w)
				return
			}
		}
		note(summary)
		reply(w, status, body)
	}
}

func verify(ctx context.Context, office provider, q question) (bool, any, string) {
	ok, err := office.Verify(ctx, q.Payload, q.Requirements)
	if err == nil {
		return true, ok, "valid"
	}
	no := x402.VerifyResponse{InvalidReason: "unexpected_verify_error", InvalidMessage: err.Error(),
		Payer: q.authorization().payer.Hex()}
	if known := new(x402.VerifyError); errors.As(err, &known) {
		no.InvalidReason, no.InvalidMessage = known.InvalidReason, known.InvalidMessage
	}
	return false, no, "not valid, " + no.InvalidReason
}

func settle(ctx context.Context, office provider, q question) (bool, any, string) {
	ok, err := office.Settle(ctx, q.Payload, q.Requirements)
	if err == nil {
		return true, ok, "paid"
	}
	no := x402.SettleResponse{ErrorReason: "unexpected_settle_error", ErrorMessage: err.Error(),
		Payer: q.authorization().payer.Hex(), Network: q.network()}
	if known := new(x402.SettleError); errors.As(err, &known) {
		no.ErrorReason, no.ErrorMessage, no.Transaction = known.ErrorReason, known.ErrorMessage, known.Transaction
	}
	return false, no, "not paid, " + no.ErrorReason
}

// tidy reads a payment like banks that are less strict than the official Go code. The official code in Python
// ignores spaces in a nonce, and the one in TypeScript adds a zero that is missing at the start. Many programs
// don't care about capital letters in names. If there are two authorizations, the official code only looks at
// the one for Permit2.
func tidy(payload json.RawMessage) json.RawMessage {
	var p struct {
		Version  int             `json:"x402Version"`
		Accepted json.RawMessage `json:"accepted"`
		Payload  struct {
			Signature     string                         `json:"signature"`
			Authorization evm.ExactEIP3009Authorization  `json:"authorization"`
			Permit2       *evm.ExactEIP3009Authorization `json:"permit2Authorization,omitempty"`
		} `json:"payload"`
	}
	if json.Unmarshal(payload, &p) != nil {
		return payload
	}
	signed := &p.Payload.Authorization
	if p.Payload.Permit2 != nil {
		*signed, p.Payload.Permit2 = *p.Payload.Permit2, nil
	}
	digits := strings.TrimPrefix(strings.ReplaceAll(signed.Nonce, " ", ""), "0x")
	signed.Nonce = "0x" + strings.Repeat("0", max(0, 64-len(digits))) + digits
	tidied, err := json.Marshal(p)
	if err != nil {
		return payload
	}
	return tidied
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// hangUp closes the connection without an answer.
func hangUp(w http.ResponseWriter) {
	if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
		conn.Close()
	}
}
