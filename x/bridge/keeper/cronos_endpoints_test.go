package keeper

import (
	"errors"
	"strings"
	"testing"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// The Cronos testnet deployment (contracts repository,
// deployments/cronos-testnet.json).
const (
	testCronosVault = "0x1c94273C0b199b139D82da3786C9eCbE189D5919"
	testCronosAsset = "0x21c2B745302353DB64C7bbf5c67B13BdA5b1Da5c"
)

func (f queryFixture) burnTo(destination, amount string) error {
	_, err := f.msgs.InitiateOutboundTransfer(f.ctx, &types.MsgInitiateOutboundTransfer{
		Sender: sdk.AccAddress(make([]byte, 20)).String(), RouteId: liveRouteID, Destination: destination, Amount: amount,
	})
	return err
}

// Audit finding: CronosBridgeVault.release reverts for recipient == vault, so
// a burn to the vault address could never be released. The chain now refuses
// the vault (and the XTC token contract) before anything is burned.
func TestOutboundToTheCronosVaultOrAssetIsRefusedBeforeBurning(t *testing.T) {
	f := newQueryFixture(t)
	if _, err := f.msgs.SubmitAttestation(f.ctx, f.submission(t, 0xc1, "60", f.keys[0], f.keys[1])); err != nil {
		t.Fatal(err)
	}
	if err := f.keeper.SetCronosEndpoints(f.ctx, types.CronosEndpoints{Vault: testCronosVault, Asset: testCronosAsset}); err != nil {
		t.Fatal(err)
	}
	bank := f.keeper.bankKeeper.(*fakeBankKeeper)
	for _, destination := range []string{testCronosVault, strings.ToLower(testCronosVault), strings.ToUpper("0x" + testCronosVault[2:]), testCronosAsset, strings.ToLower(testCronosAsset)} {
		err := f.burnTo(destination, "10")
		if !errors.Is(err, types.ErrInvalidCronosDestination) {
			t.Fatalf("burn to %s: %v", destination, err)
		}
		// Code 7's message covers every refused address, not only zero and dead.
		if !strings.Contains(err.Error(), "invalid Cronos destination: the vault cannot pay this address") || strings.Contains(err.Error(), "zero or dead") {
			t.Fatalf("burn to %s: misleading error %q", destination, err)
		}
		if bank.burned != nil || f.keeper.OutstandingAmount(f.ctx).Int64() != 60 || f.keeper.OutboundDailyUsage(f.ctx, liveRouteID).Sign() != 0 {
			t.Fatalf("refused burn to %s changed state: burned %v, outstanding %s", destination, bank.burned, f.keeper.OutstandingAmount(f.ctx))
		}
	}
	if err := f.burnTo("0x00000000000000000000000000000000000000c5", "10"); err != nil {
		t.Fatalf("burn to an ordinary address rejected: %v", err)
	}
}

func TestCronosEndpointsSurviveExportAndImport(t *testing.T) {
	f := newQueryFixture(t)
	if exported := f.keeper.ExportGenesis(f.ctx); exported.CronosVault != "" || exported.CronosAsset != "" {
		t.Fatalf("endpoints exported without being set: %+v", exported)
	}
	if err := f.keeper.SetCronosEndpoints(f.ctx, types.CronosEndpoints{Vault: testCronosVault}); err != nil {
		t.Fatal(err)
	}
	exported := f.keeper.ExportGenesis(f.ctx)
	if exported.CronosVault != testCronosVault || exported.CronosAsset != "" {
		t.Fatalf("exported endpoints vault %q asset %q", exported.CronosVault, exported.CronosAsset)
	}
	if err := exported.Validate(); err != nil {
		t.Fatal(err)
	}
	key := storetypes.NewKVStoreKey(types.StoreKey)
	ctx := testContext(key, storetypes.NewTransientStoreKey("bridge_endpoints_import")).WithBlockTime(f.ctx.BlockTime())
	k := NewKeeper(key)
	k.InitGenesis(ctx, exported)
	endpoints, err := k.GetCronosEndpoints(ctx)
	if err != nil || endpoints != (types.CronosEndpoints{Vault: testCronosVault}) {
		t.Fatalf("imported endpoints %+v, %v", endpoints, err)
	}
}

func TestGenesisValidatesCronosEndpoints(t *testing.T) {
	config := keeperRouteConfig()
	for name, state := range map[string]types.GenesisState{
		"padded vault":    {RouteConfig: &config, CronosVault: " " + testCronosVault},
		"short asset":     {RouteConfig: &config, CronosAsset: "0x1234"},
		"zero vault":      {RouteConfig: &config, CronosVault: "0x0000000000000000000000000000000000000000"},
		"dead asset":      {RouteConfig: &config, CronosAsset: types.CronosDeadAddress.Hex()},
		"vault is asset":  {RouteConfig: &config, CronosVault: testCronosVault, CronosAsset: strings.ToLower(testCronosVault)},
		"without a route": {CronosVault: testCronosVault},
	} {
		if err := state.Validate(); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	valid := types.GenesisState{RouteConfig: &config, CronosVault: testCronosVault, CronosAsset: testCronosAsset}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid endpoints rejected: %v", err)
	}
}
