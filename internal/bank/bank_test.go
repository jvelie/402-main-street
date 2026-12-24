package bank

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	x402 "github.com/x402-foundation/x402/go/v2"
	exact "github.com/x402-foundation/x402/go/v2/mechanisms/evm/exact/client"
	signer "github.com/x402-foundation/x402/go/v2/signers/evm"
	"github.com/x402-foundation/x402/go/v2/types"
)

const shopkeeper = "0x1111111111111111111111111111111111111111"

func price() types.PaymentRequirements {
	return types.PaymentRequirements{
		Scheme: "exact", Network: Network, Asset: USDC, Amount: "10000", PayTo: shopkeeper,
		MaxTimeoutSeconds: 60, Extra: map[string]any{"name": CoinName, "version": CoinVersion},
	}
}

// sign makes a payment with the official buyer code.
func sign(t *testing.T, price types.PaymentRequirements) (common.Address, types.PaymentPayload) {
	t.Helper()
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	wallet, err := signer.NewClientSignerFromPrivateKey(hex.EncodeToString(crypto.FromECDSA(key)))
	if err != nil {
		t.Fatal(err)
	}
	buyer := x402.Newx402Client().Register("eip155:*", exact.NewExactEvmScheme(wallet, nil))
	payment, err := buyer.CreatePaymentPayload(context.Background(), price, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return crypto.PubkeyToAddress(key.PublicKey), payment
}

func openBank(t *testing.T) *Bank {
	t.Helper()
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

type answer struct {
	Status      int
	IsValid     bool
	Success     bool
	Reason      string
	Transaction string
}

func (b *Bank) ask(t *testing.T, what string, payment types.PaymentPayload, price types.PaymentRequirements) (answer, error) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"x402Version": 2, "paymentPayload": payment, "paymentRequirements": price})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(b.URL+"/"+what, "application/json", bytes.NewReader(body))
	if err != nil {
		return answer{}, err
	}
	defer resp.Body.Close()
	var raw struct {
		IsValid, Success                        bool
		InvalidReason, ErrorReason, Transaction string
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	return answer{resp.StatusCode, raw.IsValid, raw.Success, raw.InvalidReason + raw.ErrorReason, raw.Transaction}, nil
}

func TestAnOrdinaryPayment(t *testing.T) {
	b := openBank(t)
	payer, payment := sign(t, price())
	b.OpenAccount(payer, nil)

	if got, err := b.ask(t, "verify", payment, price()); err != nil || !got.IsValid {
		t.Fatalf("verify: %+v, %v", got, err)
	}
	if n := len(b.Statement(payer)); n != 0 {
		t.Fatalf("asking whether a payment is good moved money %d times", n)
	}
	paid, err := b.ask(t, "settle", payment, price())
	if err != nil || !paid.Success {
		t.Fatalf("settle: %+v, %v", paid, err)
	}
	statement := b.Statement(payer)
	if len(statement) != 1 || statement[0].Tx != paid.Transaction || statement[0].Units.String() != "10000" ||
		statement[0].To != common.HexToAddress(shopkeeper) {
		t.Fatalf("statement: %+v", statement)
	}

	again, err := b.ask(t, "settle", payment, price())
	if err != nil || again.Success || len(b.Statement(payer)) != 1 {
		t.Fatalf("the same payment was taken twice: %+v, %v", again, err)
	}
	if got, err := b.ask(t, "verify", payment, price()); err != nil || got.IsValid {
		t.Fatalf("a used payment still looks good: %+v, %v", got, err)
	}
}

// The reasons are the official provider's own words, so shops see here what they would see for real.
func TestPaymentsTheBankTurnsDown(t *testing.T) {
	wrongName := price()
	wrongName.Extra = map[string]any{"name": "USD Coin", "version": CoinVersion} // right on Base, wrong on Base Sepolia
	otherShop := price()
	otherShop.PayTo = "0x2222222222222222222222222222222222222222"
	cheaper := price()
	cheaper.Amount = "9999"

	for name, c := range map[string]struct {
		signed, asked types.PaymentRequirements
		poor          bool
		want          string
	}{
		"empty wallet":             {price(), price(), true, "invalid_exact_evm_insufficient_balance"},
		"wrong name for the coin":  {wrongName, wrongName, false, "invalid_exact_evm_signature"},
		"made out to another shop": {otherShop, price(), false, "invalid_exact_evm_payload_recipient_mismatch"},
		"too little":               {cheaper, price(), false, "invalid_exact_evm_payload_authorization_value_mismatch"},
	} {
		t.Run(name, func(t *testing.T) {
			b := openBank(t)
			payer, payment := sign(t, c.signed)
			if !c.poor {
				b.OpenAccount(payer, nil)
			}
			got, err := b.ask(t, "verify", payment, c.asked)
			if err != nil || got.IsValid || got.Reason != c.want {
				t.Errorf("got %+v, %v; want %s", got, err, c.want)
			}
		})
	}
}

func TestTroubles(t *testing.T) {
	t.Run("closed", func(t *testing.T) {
		b := openBank(t)
		payer, payment := sign(t, price())
		b.OpenAccount(payer, nil)
		b.Trouble(payer, Trouble{Closed: true})
		if got, err := b.ask(t, "verify", payment, price()); err != nil || got.Status != http.StatusServiceUnavailable {
			t.Errorf("got %+v, %v", got, err)
		}
		other, second := sign(t, price())
		b.OpenAccount(other, nil)
		if got, _ := b.ask(t, "verify", second, price()); !got.IsValid {
			t.Errorf("another customer noticed: %+v", got)
		}
	})
	t.Run("broke", func(t *testing.T) {
		b := openBank(t)
		payer, payment := sign(t, price())
		b.OpenAccount(payer, nil)
		b.Trouble(payer, Trouble{Broke: true})
		if got, _ := b.ask(t, "verify", payment, price()); !got.IsValid {
			t.Errorf("the payment should look good at first: %+v", got)
		}
		if got, _ := b.ask(t, "settle", payment, price()); got.Success || len(b.Statement(payer)) != 0 {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("slow", func(t *testing.T) {
		b := openBank(t)
		payer, payment := sign(t, price())
		b.OpenAccount(payer, nil)
		b.Trouble(payer, Trouble{Takes: 300 * time.Millisecond})
		start := time.Now()
		got, _ := b.ask(t, "settle", payment, price())
		if took := time.Since(start); !got.Success || took < 300*time.Millisecond {
			t.Errorf("got %+v after %s", got, took)
		}
	})
	t.Run("pending", func(t *testing.T) {
		b := openBank(t)
		payer, payment := sign(t, price())
		b.OpenAccount(payer, nil)
		b.Trouble(payer, Trouble{Pending: true})
		first, _ := b.ask(t, "settle", payment, price())
		if first.Success || first.Reason != "settlement_pending" || first.Transaction == "" {
			t.Errorf("first answer: %+v", first)
		}
		second, _ := b.ask(t, "settle", payment, price())
		if !second.Success || second.Transaction != first.Transaction || len(b.Statement(payer)) != 1 {
			t.Errorf("second answer: %+v", second)
		}
	})
	t.Run("answer lost", func(t *testing.T) {
		b := openBank(t)
		payer, payment := sign(t, price())
		b.OpenAccount(payer, nil)
		b.Trouble(payer, Trouble{AnswerLost: true})
		if got, err := b.ask(t, "settle", payment, price()); err == nil {
			t.Errorf("the answer got through: %+v", got)
		}
		if len(b.Statement(payer)) != 1 {
			t.Error("the money didn't move")
		}
		if got, err := b.ask(t, "settle", payment, price()); err != nil || got.Success {
			t.Errorf("asking again: %+v, %v", got, err)
		}
	})
}
