package cmd

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateConsensusKeyAlgo(t *testing.T) {
	require.NoError(t, validateConsensusKeyAlgo("ml_dsa_65"))
	require.NoError(t, validateConsensusKeyAlgo("ed25519"))
	for _, algo := range []string{"", "secp256k1", "bls12_381", "ML_DSA_65"} {
		require.Error(t, validateConsensusKeyAlgo(algo), algo)
	}
}

func TestApproveGenesisValidators(t *testing.T) {
	appState := json.RawMessage(`{
		"bank": {"balances": [{"address": "xtc1authority"}, {"address": "xtc1other"}]},
		"genutil": {"gen_txs": [
			{"body": {"messages": [{"validator_address": "xtcvaloper1a", "value": {"denom": "atest", "amount": "100"}}]}},
			{"body": {"messages": [{"validator_address": "xtcvaloper1b", "value": {"denom": "atest", "amount": "100"}}]}}
		]},
		"staking": {"params": {}}
	}`)
	out, err := approveGenesisValidators(appState)
	require.NoError(t, err)

	var state map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(out, &state))
	require.JSONEq(t, `{
		"authority": "xtc1authority",
		"approved_validators": ["xtcvaloper1a", "xtcvaloper1b"],
		"max_approved_validators": 2,
		"minimum_self_delegation": "100atest"
	}`, string(state["validator_admission"]))
	require.JSONEq(t, `{"params": {}}`, string(state["staking"]))

	_, err = approveGenesisValidators(json.RawMessage(`{"bank": {"balances": []}, "genutil": {"gen_txs": []}}`))
	require.Error(t, err)
}
