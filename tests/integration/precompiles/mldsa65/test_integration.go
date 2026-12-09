package mldsa65

import (
	"crypto/rand"
	"math/big"
	"testing"

	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	//nolint:revive // dot imports are fine for Ginkgo
	. "github.com/onsi/ginkgo/v2"
	//nolint:revive // dot imports are fine for Ginkgo
	. "github.com/onsi/gomega"

	abcitypes "github.com/cometbft/cometbft/abci/types"

	precompile "github.com/xitcoin-xtc/pos-chain/precompiles/mldsa65"
	testcontracts "github.com/xitcoin-xtc/pos-chain/precompiles/testutil/contracts"
	"github.com/xitcoin-xtc/pos-chain/testutil/integration/evm/factory"
	"github.com/xitcoin-xtc/pos-chain/testutil/integration/evm/grpc"
	"github.com/xitcoin-xtc/pos-chain/testutil/integration/evm/network"
	"github.com/xitcoin-xtc/pos-chain/testutil/integration/evm/utils"
	testkeyring "github.com/xitcoin-xtc/pos-chain/testutil/keyring"
	testutiltypes "github.com/xitcoin-xtc/pos-chain/testutil/types"
	evmtypes "github.com/xitcoin-xtc/pos-chain/x/vm/types"
)

// TestPrecompileIntegrationTestSuite calls the ML-DSA-65 verification
// precompile with Ethereum transactions on a network that activates it.
func TestPrecompileIntegrationTestSuite(t *testing.T, create network.CreateEvmApp, options ...network.ConfigOption) {
	_ = Describe("Calling the ML-DSA-65 precompile directly", Label("ML-DSA-65 Precompile"), Ordered, func() {
		var (
			nw      network.Network
			tf      factory.TxFactory
			gh      grpc.Handler
			keyring testkeyring.Keyring
			address common.Address
			pk      []byte
			sk      *mldsa65.PrivateKey
		)

		BeforeAll(func() {
			keyring = testkeyring.New(1)
			opts := []network.ConfigOption{
				network.WithPreFundedAccounts(keyring.GetAllAccAddrs()...),
			}
			opts = append(opts, options...)
			nw = network.New(create, opts...)
			gh = grpc.NewIntegrationHandler(nw)
			tf = factory.New(nw, gh)
			address = precompile.Precompile{}.Address()

			pub, priv, err := mldsa65.GenerateKey(rand.Reader)
			Expect(err).To(BeNil())
			pk, err = pub.MarshalBinary()
			Expect(err).To(BeNil())
			sk = priv

			params, err := gh.GetEvmParams()
			Expect(err).To(BeNil())
			Expect(params.Params.ActiveStaticPrecompiles).To(ContainElement(evmtypes.MLDSA65PrecompileAddress))
		})

		AfterEach(func() {
			Expect(nw.NextBlock()).To(BeNil())
		})

		sign := func(msg []byte) []byte {
			sig := make([]byte, mldsa65.SignatureSize)
			Expect(mldsa65.SignTo(sk, msg, nil, true, sig)).To(Succeed())
			return sig
		}

		call := func(input []byte) []byte {
			res, err := tf.ExecuteEthTx(keyring.GetKey(0).Priv, evmtypes.EvmTxArgs{To: &address, Input: input})
			Expect(err).To(BeNil())
			Expect(res.IsOK()).To(BeTrue(), res.GetLog())
			decoded, err := utils.DecodeExecTxResult(res)
			Expect(err).To(BeNil())
			Expect(decoded.VmError).To(BeEmpty())
			Expect(decoded.GasUsed).To(BeNumerically(">=", precompile.VerifyBaseGas))
			return decoded.Ret
		}

		concat := func(parts ...[]byte) []byte {
			var out []byte
			for _, p := range parts {
				out = append(out, p...)
			}
			return out
		}

		It("returns 1 for a valid signature", func() {
			msg := []byte("withdraw 10 XTC")
			Expect(call(concat(pk, sign(msg), msg))).To(Equal(common.LeftPadBytes([]byte{1}, 32)))
		})

		It("returns 0 for a signature over another message", func() {
			Expect(call(concat(pk, sign([]byte("withdraw 10 XTC")), []byte("withdraw 99 XTC")))).To(Equal(make([]byte, 32)))
		})

		It("returns 0 for a short input", func() {
			Expect(call(pk)).To(Equal(make([]byte, 32)))
		})

		It("lets the example wallet execute only calls signed by its ML-DSA-65 key", func() {
			sender := keyring.GetKey(0)
			walletContract, err := testcontracts.LoadMLDSA65WalletContract()
			Expect(err).To(BeNil())

			wallet, err := tf.DeployContract(sender.Priv, evmtypes.EvmTxArgs{}, testutiltypes.ContractDeploymentData{
				Contract:        walletContract,
				ConstructorArgs: []interface{}{pk},
			})
			Expect(err).To(BeNil())
			Expect(nw.NextBlock()).To(BeNil())

			funds := big.NewInt(1e18)
			res, err := tf.ExecuteEthTx(sender.Priv, evmtypes.EvmTxArgs{To: &wallet, Amount: funds})
			Expect(err).To(BeNil())
			Expect(res.IsOK()).To(BeTrue(), res.GetLog())
			Expect(nw.NextBlock()).To(BeNil())

			receiver := common.BytesToAddress([]byte("ml-dsa-65 receiver"))
			value := big.NewInt(1e17)
			var data []byte
			word := func(b []byte) []byte { return common.LeftPadBytes(b, 32) }
			signedMessage := func(nonce int64) []byte {
				return concat(
					word(nw.GetEIP155ChainID().Bytes()),
					word(wallet.Bytes()),
					word(big.NewInt(nonce).Bytes()),
					word(receiver.Bytes()),
					word(value.Bytes()),
					crypto.Keccak256(data),
				)
			}
			execute := func(sig []byte) (abcitypes.ExecTxResult, error) {
				return tf.ExecuteContractCall(sender.Priv, evmtypes.EvmTxArgs{To: &wallet}, testutiltypes.CallArgs{
					ContractABI: walletContract.ABI,
					MethodName:  "execute",
					Args:        []interface{}{receiver, value, data, pk, sig},
				})
			}

			// A signature of another nonce is rejected.
			_, err = execute(sign(signedMessage(1)))
			Expect(err).NotTo(BeNil())
			Expect(nw.NextBlock()).To(BeNil())

			sig := sign(signedMessage(0))
			res, err = execute(sig)
			Expect(err).To(BeNil())
			Expect(res.IsOK()).To(BeTrue(), res.GetLog())
			Expect(nw.NextBlock()).To(BeNil())

			balance, err := gh.GetBalanceFromEVM(receiver.Bytes())
			Expect(err).To(BeNil())
			Expect(balance.Balance).To(Equal(value.String()))

			// The same signature cannot be replayed.
			_, err = execute(sig)
			Expect(err).NotTo(BeNil())
		})
	})

	RegisterFailHandler(Fail)
	RunSpecs(t, "ML-DSA-65 Precompile Integration Test Suite")
}
