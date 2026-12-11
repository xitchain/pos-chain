package types

import (
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/msgservice"
)

var (
	amino = codec.NewLegacyAmino()

	// ModuleCdc is reserved for tests and JSON encoding.
	ModuleCdc = codec.NewProtoCodec(codectypes.NewInterfaceRegistry())

	// AminoCdc supports legacy sign bytes.
	AminoCdc = codec.NewAminoCodec(amino) //nolint:staticcheck
)

const submitAttestationName = "xitcoin/bridge/MsgSubmitAttestation"
const initiateOutboundTransferName = "xitcoin/bridge/MsgInitiateOutboundTransfer"
const initializeRouteConfigName = "xitcoin/bridge/MsgInitializeRouteConfig"
const emergencyPauseRouteName = "xitcoin/bridge/MsgEmergencyPauseRoute"
const resumeRouteName = "xitcoin/bridge/MsgResumeRoute"
const updateRouteConfigName = "xitcoin/bridge/MsgUpdateRouteConfig"
const updateFeeParamsName = "xitcoin/bridge/MsgUpdateFeeParams"

func init() {
	RegisterLegacyAminoCodec(amino)
	amino.Seal()
}

// RegisterInterfaces registers testnet-only bridge messages.
func RegisterInterfaces(registry codectypes.InterfaceRegistry) {
	registry.RegisterImplementations(
		(*sdk.Msg)(nil),
		&MsgSubmitAttestation{},
		&MsgInitiateOutboundTransfer{},
		&MsgInitializeRouteConfig{},
		&MsgEmergencyPauseRoute{},
		&MsgResumeRoute{},
		&MsgUpdateRouteConfig{},
		&MsgUpdateFeeParams{},
	)
	msgservice.RegisterMsgServiceDesc(registry, &_Msg_serviceDesc)
}

// RegisterLegacyAminoCodec supports legacy sign bytes.
func RegisterLegacyAminoCodec(cdc *codec.LegacyAmino) {
	cdc.RegisterConcrete(&MsgSubmitAttestation{}, submitAttestationName, nil)
	cdc.RegisterConcrete(&MsgInitiateOutboundTransfer{}, initiateOutboundTransferName, nil)
	cdc.RegisterConcrete(&MsgInitializeRouteConfig{}, initializeRouteConfigName, nil)
	cdc.RegisterConcrete(&MsgEmergencyPauseRoute{}, emergencyPauseRouteName, nil)
	cdc.RegisterConcrete(&MsgResumeRoute{}, resumeRouteName, nil)
	cdc.RegisterConcrete(&MsgUpdateRouteConfig{}, updateRouteConfigName, nil)
	cdc.RegisterConcrete(&MsgUpdateFeeParams{}, updateFeeParamsName, nil)
}
