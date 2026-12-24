package customer

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	x402 "github.com/x402-foundation/x402/go/v2"
	"github.com/x402-foundation/x402/go/v2/extensions/paymentidentifier"
	xhttp "github.com/x402-foundation/x402/go/v2/http"
	exact "github.com/x402-foundation/x402/go/v2/mechanisms/evm/exact/client"
	exactv1 "github.com/x402-foundation/x402/go/v2/mechanisms/evm/exact/v1/client"
	signer "github.com/x402-foundation/x402/go/v2/signers/evm"
	"github.com/x402-foundation/x402/go/v2/types"

	"github.com/jvelie/402-main-street/internal/bank"
)

// cent is the price of everything on the menu, in units of USDC.
const cent = "10000"

// wallet pays the way real customers do: with the official x402 client.
type wallet struct {
	address common.Address
	client  *x402.X402Client
}

// newWallet makes a wallet with a pretend dollar in it.
func (t *trip) newWallet() (*wallet, error) {
	key, err := crypto.GenerateKey()
	if err != nil {
		return nil, err
	}
	signer, err := signer.NewClientSignerFromPrivateKey(hex.EncodeToString(crypto.FromECDSA(key)))
	if err != nil {
		return nil, err
	}
	w := &wallet{
		address: crypto.PubkeyToAddress(key.PublicKey),
		client: x402.Newx402Client().
			Register(bank.Network, exact.NewExactEvmScheme(signer, nil)).
			RegisterV1(bank.OldNetwork, exactv1.NewExactEvmSchemeV1(signer)),
	}
	t.bank.OpenAccount(w.address, t.hear)
	return w, nil
}

// payment is a signed permission to collect one cent, once.
type payment struct {
	header, value string
	number        string // the order number, for shops that ask for one
}

// price is what a shop asks for, in the version of x402 it speaks.
type price struct {
	version    int
	resource   *types.ResourceInfo
	extensions map[string]any
	accepts    []types.PaymentRequirements   // version 2
	acceptsV1  []types.PaymentRequirementsV1 // version 1
}

// Version 2 puts the price and the receipt in headers. Version 1 has the price in the body.
func (p price) noticeHeader() string {
	if p.version == 1 {
		return ""
	}
	return "PAYMENT-REQUIRED"
}

func (p price) receiptHeader() string {
	if p.version == 1 {
		return "X-PAYMENT-RESPONSE"
	}
	return "PAYMENT-RESPONSE"
}

// withAmount is the same offer for another amount.
func (p price) withAmount(amount string) price {
	p.accepts, p.acceptsV1 = slices.Clone(p.accepts), slices.Clone(p.acceptsV1)
	for i := range p.accepts {
		p.accepts[i].Amount = amount
	}
	for i := range p.acceptsV1 {
		p.acceptsV1[i].MaxAmountRequired = amount
	}
	return p
}

// notice reads the payment notice that comes with a 402.
func (a answer) notice() (x402.PaymentRequired, error) {
	return xhttp.Newx402HTTPClient(x402.Newx402Client()).GetPaymentRequiredResponse(flat(a.head), a.body)
}

// receipt reads the receipt that comes with a sale.
func (a answer) receipt() (*x402.SettleResponse, error) {
	return xhttp.Newx402HTTPClient(x402.Newx402Client()).GetPaymentSettleResponse(flat(a.head))
}

// read finds the price in an answer to an order without a payment.
func (t *trip) read(a answer) (price, error) {
	if a.status != http.StatusPaymentRequired {
		return price{}, fmt.Errorf("asked for the price and got %s", a)
	}
	notice, err := a.notice()
	if err != nil {
		return price{}, fmt.Errorf("can't read the price: %w", err)
	}
	p := price{version: notice.X402Version, resource: notice.Resource, extensions: notice.Extensions, accepts: notice.Accepts}
	if p.version == 1 {
		var old types.PaymentRequiredV1
		if err := json.Unmarshal(a.body, &old); err != nil {
			return price{}, fmt.Errorf("can't read the price: %w", err)
		}
		p.acceptsV1 = old.Accepts
	}
	if len(p.accepts) == 0 {
		return price{}, errors.New("the shop doesn't say how to pay")
	}
	return p, nil
}

// priceOf orders without a payment, to hear the price.
func (t *trip) priceOf(item string) (price, error) {
	return t.read(t.order(item, nil))
}

// check compares the price with what it says on the menu.
func (p price) check(payTo string) error {
	var problems []string
	want := func(what, got, want string) {
		if !strings.EqualFold(got, want) {
			problems = append(problems, fmt.Sprintf("%s is %q, not %q", what, got, want))
		}
	}
	first := p.accepts[0]
	if p.version == 1 {
		want("maxAmountRequired", p.acceptsV1[0].MaxAmountRequired, cent)
		want("network", first.Network, bank.OldNetwork)
	} else {
		want("amount", first.Amount, cent)
		want("network", first.Network, bank.Network)
	}
	want("asset", first.Asset, bank.USDC)
	want("payTo", first.PayTo, payTo)
	// Customers sign the name and version of the coin. A payment without them is not valid.
	want("extra.name", fmt.Sprint(first.Extra["name"]), bank.CoinName)
	want("extra.version", fmt.Sprint(first.Extra["version"]), bank.CoinVersion)
	if len(problems) > 0 {
		return errors.New("the price notice is wrong: " + strings.Join(problems, ", "))
	}
	return nil
}

// sign asks for the price with a new wallet, and signs a payment for it.
func (t *trip) sign(item string) (*payment, error) {
	return t.pay(item, t.order(item, nil))
}

// pay signs a payment for the price in an answer, with a new wallet.
func (t *trip) pay(item string, a answer) (*payment, error) {
	price, err := t.read(a)
	if err != nil {
		return nil, err
	}
	return t.signFor(item, price)
}

// signFor signs a payment for a price, with a new wallet.
func (t *trip) signFor(item string, price price) (*payment, error) {
	var err error
	if t.wallet, err = t.newWallet(); err != nil {
		return nil, err
	}
	signed, err := t.wallet.sign(t, price, paymentidentifier.GeneratePaymentID(""))
	if err != nil {
		return nil, fmt.Errorf("can't pay for the %s: %w", item, err)
	}
	return signed, nil
}

func (w *wallet) sign(t *trip, p price, number string) (*payment, error) {
	var signed any
	if p.version == 1 {
		chosen, err := w.client.SelectPaymentRequirementsV1(p.acceptsV1)
		if err != nil {
			return nil, err
		}
		if signed, err = w.client.CreatePaymentPayloadV1(t.ctx, chosen); err != nil {
			return nil, err
		}
	} else {
		chosen, err := w.client.SelectPaymentRequirements(p.accepts)
		if err != nil {
			return nil, err
		}
		// This leaves the number out if the shop doesn't ask for one.
		if err := paymentidentifier.AppendPaymentIdentifierToExtensions(p.extensions, number); err != nil {
			return nil, err
		}
		if signed, err = w.client.CreatePaymentPayload(t.ctx, chosen, p.resource, p.extensions); err != nil {
			return nil, err
		}
	}
	payload, err := json.Marshal(signed)
	if err != nil {
		return nil, err
	}
	headers, err := xhttp.Newx402HTTPClient(w.client).EncodePaymentSignatureHeader(payload)
	if err != nil {
		return nil, err
	}
	for header, value := range headers {
		return &payment{header, value, number}, nil
	}
	return nil, errors.New("the x402 client returned no payment header")
}

// flat turns headers into the shape the official client wants.
func flat(head http.Header) map[string]string {
	out := make(map[string]string, len(head))
	for name := range head {
		out[name] = head.Get(name)
	}
	return out
}
