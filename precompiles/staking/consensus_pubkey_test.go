package staking

import (
	"testing"

	"github.com/stretchr/testify/require"

	cmtmldsa65 "github.com/cometbft/cometbft/crypto/mldsa65"

	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
)

func TestConsensusPubKeyFromBytes(t *testing.T) {
	ed := ed25519.GenPrivKey().PubKey().Bytes()
	pk, err := consensusPubKeyFromBytes(ed)
	require.NoError(t, err)
	require.IsType(t, &ed25519.PubKey{}, pk)
	require.Equal(t, ed, pk.Bytes())

	mldsaKey, err := mldsa65.GenPrivKey()
	require.NoError(t, err)
	pq := mldsaKey.PubKey().Bytes()
	require.Len(t, pq, cmtmldsa65.PubKeySize)
	pk, err = consensusPubKeyFromBytes(pq)
	require.NoError(t, err)
	require.IsType(t, &mldsa65.PubKey{}, pk)
	require.Equal(t, pq, pk.Bytes())
	require.Equal(t, "ml_dsa_65", pk.Type())

	for _, size := range []int{0, 4, 31, 33, 1951, 1953} {
		_, err = consensusPubKeyFromBytes(make([]byte, size))
		require.ErrorContains(t, err, "consensus pubkey len is invalid")
	}
}
