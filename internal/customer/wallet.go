package customer

import (
	"encoding/base64"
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

// wallet pays the way real customers do: with the official x402 client. It sends back everything that was on the
// price notice, and nobody has to know what it means.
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
	number        string // the customer's own number for the order. Most programs don't have one.
}

// text is what it says in a payment.
func (p payment) text() string {
	text, _ := base64.StdEncoding.DecodeString(p.value)
	return string(text)
}

// nonce is the number of a payment. There are no two with the same.
func (p payment) nonce() string {
	_, nonce, _ := strings.Cut(p.text(), `"nonce":"`)
	nonce, _, _ = strings.Cut(nonce, `"`)
	return nonce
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

// numbered tells whether the shop only takes orders that have a number.
func (p price) numbered() bool {
	return paymentidentifier.IsPaymentIdentifierRequired(p.extensions[paymentidentifier.PAYMENT_IDENTIFIER])
}

// bare is the same offer for a simple program, which only sends back what it has to.
func (p price) bare() price {
	all := p.extensions
	p.extensions = nil
	if number := paymentidentifier.PAYMENT_IDENTIFIER; paymentidentifier.IsPaymentIdentifierRequired(all[number]) {
		p.extensions = map[string]any{number: all[number]}
	}
	return p
}

// changed is the same offer with another amount, or for somebody else.
func (p price) changed(amount, payTo string) price {
	p.accepts, p.acceptsV1 = slices.Clone(p.accepts), slices.Clone(p.acceptsV1)
	for i := range p.accepts {
		p.accepts[i].Amount, p.accepts[i].PayTo = amount, payTo
	}
	for i := range p.acceptsV1 {
		p.acceptsV1[i].MaxAmountRequired, p.acceptsV1[i].PayTo = amount, payTo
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

// compare is nil if the receipt in an answer is the one for a payment.
func (t *trip) compare(a answer, p *payment) error {
	receipt, err := a.receipt()
	if err != nil {
		return fmt.Errorf("got no receipt: %w", err)
	}
	transaction := "nothing about this payment"
	for _, paid := range t.statement() {
		if strings.EqualFold(paid.Nonce.Hex(), p.nonce()) {
			transaction = paid.Tx
		}
	}
	if !receipt.Success || receipt.Transaction != transaction {
		return fmt.Errorf("the receipt says success=%t, transaction=%q, but the bank says %s", receipt.Success, receipt.Transaction, transaction)
	}
	return nil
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
	network := bank.Network
	if p.version == 1 {
		var old types.PaymentRequiredV1
		if err := json.Unmarshal(a.body, &old); err != nil {
			return price{}, fmt.Errorf("can't read the price: %w", err)
		}
		p.acceptsV1, network = old.Accepts, bank.OldNetwork
	}
	// A shop may take other money, too, but this is all that customers have.
	for i := len(p.accepts) - 1; i >= 0; i-- {
		if way := p.accepts[i]; way.Scheme != "exact" || way.Network != network || !strings.EqualFold(way.Asset, bank.USDC) {
			p.accepts = slices.Delete(p.accepts, i, i+1)
			if p.version == 1 {
				p.acceptsV1 = slices.Delete(p.acceptsV1, i, i+1)
			}
		}
	}
	if len(p.accepts) == 0 {
		return price{}, fmt.Errorf(`the price notice has nothing with scheme "exact", network %q and asset %q`, network, bank.USDC)
	}
	return p, p.check(t.shop.PayTo)
}

// priceOf orders without a payment, to hear the price.
func (t *trip) priceOf(item string) (price, error) {
	return t.read(t.order(item, nil))
}

// check compares the price with what a joke, a poem or a song should cost.
func (p price) check(payTo string) error {
	var problems []string
	want := func(what, got, want string) {
		if !strings.EqualFold(got, want) {
			problems = append(problems, fmt.Sprintf("%s is %q, not %q", what, got, want))
		}
	}
	for i, way := range p.accepts {
		if p.version == 1 {
			want("maxAmountRequired", p.acceptsV1[i].MaxAmountRequired, cent)
		} else {
			want("amount", way.Amount, cent)
		}
		want("payTo", way.PayTo, payTo)
		// Customers sign the name and version of the coin. A payment without them is not valid.
		want("extra.name", fmt.Sprint(way.Extra["name"]), bank.CoinName)
		want("extra.version", fmt.Sprint(way.Extra["version"]), bank.CoinVersion)
		if way.MaxTimeoutSeconds > 3600 { // nobody likes to sign a payment that is good for so long
			problems = append(problems, fmt.Sprintf("maxTimeoutSeconds is %d, which is more than an hour", way.MaxTimeoutSeconds))
		}
	}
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
	return t.signFor(item, price, "")
}

// signFor signs a payment for a price, with a new wallet.
func (t *trip) signFor(item string, price price, number string) (*payment, error) {
	var err error
	if t.wallet, err = t.newWallet(); err != nil {
		return nil, err
	}
	signed, err := t.wallet.sign(t, price, number)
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
		if number == "" && p.numbered() {
			number = paymentidentifier.GeneratePaymentID("")
		}
		if number != "" { // this leaves it out if the shop doesn't ask for one
			if err := paymentidentifier.AppendPaymentIdentifierToExtensions(p.extensions, number); err != nil {
				return nil, err
			}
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
