package bank

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/x402-foundation/x402/go/v2/mechanisms/evm"
)

// The chain knows one coin: test USDC on Base Sepolia, at its real address and with its real name
// and version. A shop that gets one of these wrong fails here the way it would on the network.
const (
	Network     = "eip155:84532"
	OldNetwork  = "base-sepolia" // the same network, as version 1 of x402 spells it
	USDC        = "0x036CbD53842c5426634e7929541eC2318f3dCF7e"
	CoinName    = "USDC"
	CoinVersion = "2"
)

var (
	coin        = common.HexToAddress(USDC)
	multicall   = common.HexToAddress(evm.MULTICALL3Address)
	relayer     = common.HexToAddress("0xba4ba4ba4ba4ba4ba4ba4ba4ba4ba4ba4ba4ba4b")
	coinMethods = bySelector(evm.ERC20NameABI, evm.ERC20VersionABI, evm.ERC20BalanceOfABI,
		evm.AuthorizationStateABI, evm.TransferWithAuthorizationVRSABI)
	batchABI = mustParse(evm.Multicall3TryAggregateABI)
	eventABI = mustParse(evm.ERC20TransferEventABI)
)

// Transfer is money that moved.
type Transfer struct {
	From, To common.Address
	Units    *big.Int    // 10000 units of USDC are one cent
	Nonce    common.Hash // the number of the signed payment
	Tx       string
}

// chain is a pretend blockchain. The official x402 provider code uses it through the calls it would
// send to a real node: contract calldata goes in, return data or a revert comes out.
type chain struct {
	mu        sync.Mutex
	balances  map[common.Address]*big.Int
	spent     map[authorization]bool
	transfers []Transfer
	troubles  map[common.Address]Trouble
	asked     map[string]bool // transactions whose receipt was asked for at least once
}

// authorization identifies one signed permission to take money. The coin lets each be used once.
type authorization struct {
	payer common.Address
	nonce [32]byte
}

func newChain() *chain {
	return &chain{
		balances: map[common.Address]*big.Int{},
		spent:    map[authorization]bool{},
		troubles: map[common.Address]Trouble{},
		asked:    map[string]bool{},
	}
}

func (c *chain) balance(of common.Address) *big.Int {
	if b := c.balances[of]; b != nil {
		return b
	}
	return new(big.Int)
}

// call runs a contract call without keeping its effects, like eth_call. Callers hold c.mu.
func (c *chain) call(to common.Address, data []byte) ([]byte, error) {
	if to == multicall {
		return c.batch(data)
	}
	if to != coin {
		return nil, revert("there is no contract at " + to.Hex())
	}
	method, args, err := decode(data)
	if err != nil {
		return nil, err
	}
	switch method.Name {
	case "name":
		return method.Outputs.Pack(CoinName)
	case "version":
		return method.Outputs.Pack(CoinVersion)
	case "balanceOf":
		return method.Outputs.Pack(c.balance(args[0].(common.Address)))
	case "authorizationState":
		return method.Outputs.Pack(c.spent[authorization{args[0].(common.Address), args[1].([32]byte)}])
	default:
		_, _, err := c.checkTransfer(args)
		return nil, err
	}
}

// batch answers Multicall3's tryAggregate, which the provider uses to find out why a payment fails.
func (c *chain) batch(data []byte) ([]byte, error) {
	method := batchABI.Methods[evm.FunctionTryAggregate]
	args, err := method.Inputs.Unpack(data[4:])
	if err != nil {
		return nil, err
	}
	var in struct {
		RequireSuccess bool
		Calls          []struct {
			Target   common.Address
			CallData []byte
		}
	}
	if err := method.Inputs.Copy(&in, args); err != nil {
		return nil, err
	}
	type result struct {
		Success    bool
		ReturnData []byte
	}
	out := make([]result, len(in.Calls))
	for i, one := range in.Calls {
		ret, err := c.call(one.Target, one.CallData)
		out[i] = result{Success: err == nil, ReturnData: ret}
	}
	return method.Outputs.Pack(out)
}

// checkTransfer applies the coin's own rules to a transferWithAuthorization call, in the order and
// with the messages of the USDC contract.
func (c *chain) checkTransfer(args []any) (Transfer, authorization, error) {
	auth := authorization{args[0].(common.Address), args[5].([32]byte)}
	t := Transfer{From: auth.payer, To: args[1].(common.Address), Units: args[2].(*big.Int), Nonce: auth.nonce}
	after, before := args[3].(*big.Int), args[4].(*big.Int)

	now := big.NewInt(time.Now().Unix())
	switch {
	case now.Cmp(after) <= 0:
		return t, auth, revert("FiatTokenV2: authorization is not yet valid")
	case now.Cmp(before) >= 0:
		return t, auth, revert("FiatTokenV2: authorization is expired")
	case c.spent[auth]:
		return t, auth, revert("FiatTokenV2: authorization is used or canceled")
	}

	hash, err := evm.HashEIP3009Authorization(evm.ExactEIP3009Authorization{
		From: t.From.Hex(), To: t.To.Hex(), Value: t.Units.String(),
		ValidAfter: after.String(), ValidBefore: before.String(), Nonce: common.Hash(auth.nonce).Hex(),
	}, evm.ChainIDBaseSepolia, USDC, CoinName, CoinVersion)
	if err != nil {
		return t, auth, err
	}
	v, r, s := args[6].(uint8), args[7].([32]byte), args[8].([32]byte)
	key, err := crypto.SigToPub(hash, append(append(r[:], s[:]...), v-27))
	if err != nil || crypto.PubkeyToAddress(*key) != t.From {
		return t, auth, revert("FiatTokenV2: invalid signature")
	}

	if c.balance(t.From).Cmp(t.Units) < 0 {
		return t, auth, revert("ERC20: transfer amount exceeds balance")
	}
	return t, auth, nil
}

// The rest of this file is what the official provider asks of a chain (evm.FacilitatorEvmSigner).

var _ evm.FacilitatorEvmSigner = (*chain)(nil)

// ReadContract calls a contract without changing anything.
func (c *chain) ReadContract(_ context.Context, address string, abiJSON []byte, function string, args ...any) (any, error) {
	parsed, err := abi.JSON(bytes.NewReader(abiJSON))
	if err != nil {
		return nil, err
	}
	data, err := parsed.Pack(function, args...)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	ret, err := c.call(common.HexToAddress(address), data)
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	values, err := parsed.Unpack(function, ret)
	switch {
	case err != nil:
		return nil, err
	case len(values) == 0:
		return nil, nil
	case len(values) == 1:
		return values[0], nil
	default:
		return values, nil
	}
}

// WriteContract sends a transaction. The only one this chain carries out is a payment in its coin.
func (c *chain) WriteContract(_ context.Context, address string, abiJSON []byte, function string, _ []byte, args ...any) (string, error) {
	parsed, err := abi.JSON(bytes.NewReader(abiJSON))
	if err != nil {
		return "", err
	}
	data, err := parsed.Pack(function, args...)
	if err != nil {
		return "", err
	}
	method, decoded, err := decode(data)
	if err != nil {
		return "", err
	}
	if common.HexToAddress(address) != coin || method.Name != evm.FunctionTransferWithAuthorization {
		return "", revert("this chain only carries payments in USDC")
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if payer := decoded[0].(common.Address); c.troubles[payer].Broke {
		c.balances[payer] = new(big.Int)
	}
	t, auth, err := c.checkTransfer(decoded)
	if err != nil {
		return "", err
	}
	t.Tx = crypto.Keccak256Hash(data).Hex()
	c.spent[auth] = true
	c.balances[t.From] = new(big.Int).Sub(c.balance(t.From), t.Units)
	c.balances[t.To] = new(big.Int).Add(c.balance(t.To), t.Units)
	c.transfers = append(c.transfers, t)
	return t.Tx, nil
}

// WaitForTransactionReceipt waits for a payment to be confirmed, for as long as the payer's trouble says.
func (c *chain) WaitForTransactionReceipt(ctx context.Context, tx string) (*evm.TransactionReceipt, error) {
	c.mu.Lock()
	var paid *Transfer
	for i := range c.transfers {
		if c.transfers[i].Tx == tx {
			paid = &c.transfers[i]
		}
	}
	if paid == nil {
		c.mu.Unlock()
		return nil, fmt.Errorf("unknown transaction %s", tx)
	}
	trouble, first := c.troubles[paid.From], !c.asked[tx]
	c.asked[tx] = true
	c.mu.Unlock()

	if trouble.Pending && first {
		return nil, errors.New("timed out waiting for the receipt")
	}
	select {
	case <-time.After(trouble.Takes):
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	event := eventABI.Events["Transfer"]
	value, err := event.Inputs.NonIndexed().Pack(paid.Units)
	if err != nil {
		return nil, err
	}
	return &evm.TransactionReceipt{Status: evm.TxStatusSuccess, BlockNumber: 1, TxHash: tx, Logs: []*types.Log{{
		Address: coin,
		Topics:  []common.Hash{event.ID, common.BytesToHash(paid.From[:]), common.BytesToHash(paid.To[:])},
		Data:    value,
	}}}, nil
}

// GetAddresses returns the account that sends the bank's transactions.
func (c *chain) GetAddresses() []string { return []string{relayer.Hex()} }

// GetChainID returns the number of the pretend network.
func (c *chain) GetChainID(context.Context) (*big.Int, error) { return evm.ChainIDBaseSepolia, nil }

// GetCode tells contracts (which have code) from ordinary wallets (which have none).
func (c *chain) GetCode(_ context.Context, address string) ([]byte, error) {
	if at := common.HexToAddress(address); at == coin || at == multicall {
		return []byte{0xfe}, nil
	}
	return nil, nil
}

// GetBalance returns how much of the coin an address holds.
func (c *chain) GetBalance(_ context.Context, address, token string) (*big.Int, error) {
	if common.HexToAddress(token) != coin {
		return nil, revert("there is no contract at " + token)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return new(big.Int).Set(c.balance(common.HexToAddress(address))), nil
}

// VerifyTypedData checks a signature made by an ordinary wallet.
func (c *chain) VerifyTypedData(_ context.Context, address string, domain evm.TypedDataDomain,
	fields map[string][]evm.TypedDataField, primary string, message map[string]any, signature []byte) (bool, error) {
	hash, err := evm.HashTypedData(domain, fields, primary, message)
	if err != nil {
		return false, err
	}
	return evm.VerifyEOASignature(hash, signature, common.HexToAddress(address))
}

// SendTransaction would deploy a smart wallet. The street's customers all use ordinary ones.
func (c *chain) SendTransaction(context.Context, string, []byte) (string, error) {
	return "", errors.New("this chain does not deploy contracts")
}

func revert(reason string) error { return errors.New("execution reverted: " + reason) }

func decode(data []byte) (abi.Method, []any, error) {
	if len(data) < 4 {
		return abi.Method{}, nil, revert("no function was named")
	}
	method, ok := coinMethods[[4]byte(data[:4])]
	if !ok {
		return abi.Method{}, nil, revert("the coin has no such function")
	}
	args, err := method.Inputs.Unpack(data[4:])
	return method, args, err
}

func mustParse(abiJSON []byte) abi.ABI {
	parsed, err := abi.JSON(bytes.NewReader(abiJSON))
	if err != nil {
		panic(err)
	}
	return parsed
}

func bySelector(abis ...[]byte) map[[4]byte]abi.Method {
	methods := map[[4]byte]abi.Method{}
	for _, one := range abis {
		for _, m := range mustParse(one).Methods {
			methods[[4]byte(m.ID)] = m
		}
	}
	return methods
}
