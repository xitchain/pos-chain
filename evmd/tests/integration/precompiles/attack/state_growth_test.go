package attack

// EIP-161: an account that an EVM call merely touches is not written. Every
// call touches its target (a STATICCALL adds a zero balance to it), and the
// StateDB used to commit such an account as a new, empty auth account with
// its own account number, for the gas of a cold account access: state
// growth about ten times cheaper than an account creation on Ethereum,
// which deletes touched empty accounts at the end of each transaction.
//
// Account numbers are not a counter on this chain: x/auth derives each one
// from the block height, the app hash, the transaction index and the
// address (authtypes.GenerateID), so an account that is not written takes
// no number and shifts no other account's number.

import (
	"crypto/sha256"
	"fmt"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"

	testcontracts "github.com/xitcoin-xtc/pos-chain/precompiles/testutil/contracts"
	evmtypes "github.com/xitcoin-xtc/pos-chain/x/vm/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
)

// freshAddresses returns n deterministic addresses that no account uses.
func freshAddresses(label string, n int) []common.Address {
	addresses := make([]common.Address, n)
	for i := range addresses {
		seed := sha256.Sum256([]byte(fmt.Sprintf("precompile-attack/fresh/%s/%d", label, i)))
		addresses[i] = common.BytesToAddress(seed[:20])
	}
	return addresses
}

func (c *chain) accountCount() int {
	count := 0
	c.app.AccountKeeper.IterateAccounts(c.net.GetContext(), func(sdk.AccountI) bool {
		count++
		return false
	})
	return count
}

// nextBlockAccountNumber is the account number that x/auth gives an
// account created by the first transaction of the next block.
func (c *chain) nextBlockAccountNumber(address common.Address) uint64 {
	header := cmtproto.Header{Height: c.net.GetContext().BlockHeight() + 1, AppHash: c.app.LastCommitID().Hash}
	return authtypes.GenerateID(sdk.Context{}.WithBlockHeader(header).WithTxIndex(0), authtypes.NewBaseAccountWithAddress(address.Bytes()))
}

func (c *chain) account(address common.Address) sdk.AccountI {
	return c.app.AccountKeeper.GetAccount(c.net.GetContext(), address.Bytes())
}

func (c *chain) evmGasUsed(tb testing.TB, key testKey, to common.Address, method string, args ...interface{}) uint64 {
	tb.Helper()
	toucherABI := loadContract(tb, testcontracts.LoadAccountToucherContract)
	res, err := c.send(tb, key, to, toucherABI.ABI, nil, 10_000_000, method, args...)
	require.NoError(tb, err)
	ethRes, err := evmtypes.DecodeTxResponse(res.Data)
	require.NoError(tb, err)
	return ethRes.MaxUsedGas
}

func TestTouchedEmptyAccountsAreNotWritten(t *testing.T) {
	c := newChain(t)
	toucherABI := loadContract(t, testcontracts.LoadAccountToucherContract)
	toucher := c.deploy(t, c.users[0], toucherABI, oneXTC)
	require.NotNil(t, c.account(toucher), "a deployed contract has an account")

	t.Run("touched addresses get no account", func(t *testing.T) {
		const n = 50
		targets := freshAddresses("touched", n)
		// Precompiles touched by a successful STATICCALL: ecrecover,
		// sha256 and identity.
		targets = append(targets, common.BytesToAddress([]byte{1}), common.BytesToAddress([]byte{2}), common.BytesToAddress([]byte{4}))
		for _, target := range targets {
			require.Nil(t, c.account(target))
		}
		none := c.evmGasUsed(t, c.users[0], toucher, "touch", []common.Address{})
		accounts := c.accountCount()

		all := c.evmGasUsed(t, c.users[0], toucher, "touch", targets)
		t.Logf("touching %d empty addresses: %d gas, %d per address; %d new accounts", len(targets), all-none,
			(all-none)/uint64(len(targets)), c.accountCount()-accounts)

		for _, target := range targets {
			require.Nil(t, c.account(target), "the touched address %s got an account", target)
		}
		require.Equal(t, accounts, c.accountCount(), "touching empty addresses created accounts")
	})

	t.Run("a real creation gets its account and account number", func(t *testing.T) {
		targets := freshAddresses("touched-then-send", 20)
		recipient := freshAddresses("recipient", 1)[0]
		accounts := c.accountCount()
		number := c.nextBlockAccountNumber(recipient)

		// The targets are touched before the recipient is created, and
		// some sort before it: none of them takes an account number.
		_, err := c.send(t, c.users[0], toucher, toucherABI.ABI, nil, 3_000_000, "touchAndSend", targets, recipient, big.NewInt(1))
		require.NoError(t, err)

		for _, target := range targets {
			require.Nil(t, c.account(target))
		}
		account := c.account(recipient)
		require.NotNil(t, account, "the recipient of funds has an account")
		require.Equal(t, number, account.GetAccountNumber())
		require.Equal(t, accounts+1, c.accountCount(), "only the recipient got an account")
		require.Equal(t, "1", c.bankBalance(t, recipient).String())
		c.requireInvariants(t, toucher, recipient)
	})

	t.Run("an existing empty account is kept", func(t *testing.T) {
		// The mint module account exists and holds no EVM balance, nonce
		// or code: empty in the EIP-161 sense.
		existing := common.BytesToAddress(authtypes.NewModuleAddress(minttypes.ModuleName))
		account := c.account(existing)
		require.NotNil(t, account)
		require.Zero(t, c.bankBalance(t, existing).Sign())

		_, err := c.send(t, c.users[0], toucher, toucherABI.ABI, nil, 3_000_000, "touch", []common.Address{existing})
		require.NoError(t, err)
		require.NotNil(t, c.account(existing), "a touch deleted an existing account")
		require.Equal(t, account.GetAccountNumber(), c.account(existing).GetAccountNumber())
	})

	t.Run("a CREATE2 address touched, then funded, then deployed", func(t *testing.T) {
		salt := [32]byte{0x16, 0x1}
		predicted, ok := c.query(t, toucher, toucherABI.ABI, "predict", salt)[0].(common.Address)
		require.True(t, ok)
		require.Nil(t, c.account(predicted))

		// Touched while empty: no account.
		_, err := c.send(t, c.users[0], toucher, toucherABI.ABI, nil, 3_000_000, "touch", []common.Address{predicted})
		require.NoError(t, err)
		require.Nil(t, c.account(predicted))

		// Funded: an account is created.
		number := c.nextBlockAccountNumber(predicted)
		_, err = c.includeEthTx(t, c.users[1], evmtypes.EvmTxArgs{To: &predicted, Amount: oneXTC, GasLimit: 100_000})
		require.NoError(t, err)
		require.NotNil(t, c.account(predicted))
		require.Equal(t, number, c.account(predicted).GetAccountNumber())

		// Deployed with CREATE2 on top of the funds.
		_, err = c.send(t, c.users[0], toucher, toucherABI.ABI, nil, 3_000_000, "deploy", salt)
		require.NoError(t, err)
		ctx := c.net.GetContext()
		require.True(t, c.app.EVMKeeper.IsContract(ctx, predicted), "the CREATE2 contract was not deployed")
		require.Equal(t, number, c.account(predicted).GetAccountNumber())
		require.Equal(t, oneXTC.String(), c.bankBalance(t, predicted).String())
		require.Equal(t, uint64(1), c.app.EVMKeeper.GetNonce(ctx, predicted))
		c.requireInvariants(t, toucher, predicted)
	})
}
