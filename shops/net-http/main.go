package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	x402 "github.com/x402-foundation/x402/go/v2"
	"github.com/x402-foundation/x402/go/v2/extensions/paymentidentifier"
	x402http "github.com/x402-foundation/x402/go/v2/http"
	"github.com/x402-foundation/x402/go/v2/http/nethttp"
	evm "github.com/x402-foundation/x402/go/v2/mechanisms/evm/exact/server"
	"github.com/x402-foundation/x402/go/v2/types"
)

var menu = map[string]func() (string, error){
	"joke": func() (string, error) {
		return "Why don't jokes take credit cards? The fee is bigger than the punchline.", nil
	},
	"poem": func() (string, error) {
		time.Sleep(1500 * time.Millisecond) // a good poem takes a moment
		return "Roses are red, a cent is small. No account, no card, no form at all.", nil
	},
	"song": func() (string, error) {
		return "", errors.New("the song machine is broken")
	},
}

func main() {
	network := x402.Network(os.Getenv("NETWORK"))
	bank := patientBank{x402http.NewHTTPFacilitatorClient(&x402http.FacilitatorConfig{URL: os.Getenv("FACILITATOR_URL")})}
	till := x402.Newx402ResourceServer(x402.WithFacilitatorClient(bank)).Register(network, evm.NewExactEvmScheme())
	pay := nethttp.PaymentMiddleware(x402http.RoutesConfig{
		"GET /buy": {
			Accepts: x402http.PaymentOptions{{Scheme: "exact", Price: "$0.01", Network: network, PayTo: os.Getenv("PAY_TO")}},
			Extensions: map[string]any{ // lets customers number their orders
				paymentidentifier.PAYMENT_IDENTIFIER: paymentidentifier.DeclarePaymentIdentifierExtension(false),
			},
		},
	}, till)

	shop := http.NewServeMux()
	shop.HandleFunc("GET /menu", func(w http.ResponseWriter, r *http.Request) {
		send(w, http.StatusOK, []string{"joke", "poem", "song"})
	})
	shop.HandleFunc("HEAD /buy", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMethodNotAllowed) // otherwise HEAD pays, too, but gets no goods
	})
	shop.HandleFunc("GET /buy", func(w http.ResponseWriter, r *http.Request) {
		item := r.URL.Query().Get("item")
		prepare, ok := menu[item]
		if !ok {
			send(w, http.StatusBadRequest, map[string]string{"error": "not on the menu"})
			return
		}
		text, err := prepare()
		if err != nil {
			log.Print(err)
			send(w, http.StatusInternalServerError, map[string]string{"error": "something broke"})
			return
		}
		send(w, http.StatusOK, map[string]string{"item": item, "text": text})
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), openToWebPages(remember(pay(shop)))))
}

func send(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// patientBank checks and collects the payments. If its answer gets lost, it asks again: the payment was
// good a moment ago and nobody else is using it, so if it is used up now, the lost answer was a yes.
// (Only the customer could have cancelled it in that second. If you sell something expensive, look for the
// money on the blockchain.)
type patientBank struct{ x402.FacilitatorClient }

func (b patientBank) Settle(ctx context.Context, payment, price []byte) (*x402.SettleResponse, error) {
	receipt, err := b.FacilitatorClient.Settle(ctx, payment, price)
	if no := new(x402.SettleError); err == nil || errors.As(err, &no) {
		return receipt, err // the bank did answer
	}
	receipt, err = b.FacilitatorClient.Settle(ctx, payment, price)
	if err == nil && receipt.ErrorReason == "invalid_exact_evm_nonce_already_used" {
		receipt.Success, receipt.ErrorReason = true, ""
	}
	return receipt, err
}

// remember makes sure of one order, one payment, one answer. If the connection breaks, the customer
// comes back with the same payment and gets what they paid for. If they start over with a new payment
// for the same order number, they don't pay twice. After the sale, only numbered orders are remembered:
// everything else in a payment becomes public on the blockchain.
// This memory is for one process. If you have more, keep it in a database they share.
func remember(shop http.Handler) http.Handler {
	var mu sync.Mutex
	orders := map[string]*answer{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payment := r.Header.Get("PAYMENT-SIGNATURE")
		keys := keysOf(payment)
		if len(keys) == 0 { // no payment yet, or one that nobody can read
			r.Header.Del("PAYMENT-SIGNATURE")
			shop.ServeHTTP(w, r)
			return
		}

		var a *answer
		mu.Lock()
		for _, key := range keys {
			if a == nil {
				a = orders[key]
			}
		}
		if a == nil {
			a = &answer{payment: payment, url: r.RequestURI, head: http.Header{}, status: http.StatusInternalServerError}
			for _, key := range keys {
				orders[key] = a
			}
		}
		mu.Unlock()
		if a.payment != payment || a.url != r.RequestURI {
			send(w, http.StatusConflict, map[string]string{"error": "this payment or order number is already in use"})
			return
		}

		a.once.Do(func() { // anyone else with this order waits here
			defer func() {
				forget := func() {
					mu.Lock()
					defer mu.Unlock()
					for _, key := range keys {
						delete(orders, key)
					}
				}
				sold := a.status == http.StatusOK && a.head.Get("PAYMENT-RESPONSE") != ""
				if sold && len(keys) > 1 {
					time.AfterFunc(10*time.Minute, forget)
				} else {
					forget()
				}
			}()
			shop.ServeHTTP(a, r.WithContext(context.WithoutCancel(r.Context()))) // goes on if the customer is gone
		})
		maps.Copy(w.Header(), a.head)
		w.WriteHeader(a.status)
		_, _ = w.Write(a.body.Bytes())
	})
}

// answer keeps what the shop says to an order.
type answer struct {
	payment, url string
	once         sync.Once
	head         http.Header
	status       int
	body         bytes.Buffer
}

func (a *answer) Header() http.Header         { return a.head }
func (a *answer) WriteHeader(status int)      { a.status = status }
func (a *answer) Write(b []byte) (int, error) { return a.body.Write(b) }

var usual = regexp.MustCompile(`^0x[0-9a-f]{40}0x[0-9a-f]{64}$`)

func keysOf(payment string) []string {
	raw, err := base64.StdEncoding.DecodeString(payment)
	if err != nil {
		return nil
	}
	signed, err := types.ToPaymentPayload(raw)
	if err != nil {
		return nil
	}
	paid, _ := signed.Payload["authorization"].(map[string]any)
	key := strings.ToLower(fmt.Sprintf("%v%v", paid["from"], paid["nonce"])) // this exists only once
	// A bank could read an unusual payment in another way than we do, and then one payment would look like two.
	names := map[string]bool{}
	for _, part := range []map[string]any{signed.Payload, paid} {
		for name := range part {
			names[strings.ToLower(name)] = true
		}
	}
	twice := len(names) < len(signed.Payload)+len(paid) // such as "nonce" and "Nonce"
	if twice || signed.Payload["permit2Authorization"] != nil || !usual.MatchString(key) {
		return nil
	}
	if number, err := paymentidentifier.ExtractPaymentIdentifier(*signed, true); err == nil && number != "" {
		return []string{key, number}
	}
	return []string{key}
}

func openToWebPages(shop http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "*")
		w.Header().Set("Access-Control-Expose-Headers", "PAYMENT-REQUIRED, PAYMENT-RESPONSE")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		shop.ServeHTTP(w, r)
	})
}
