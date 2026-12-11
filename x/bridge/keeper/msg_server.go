package keeper

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/ethereum/go-ethereum/common"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	errorsmod "cosmossdk.io/errors"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
)

type msgServer struct {
	keeper Keeper
}

// NewMsgServer creates the bridge settlement message server.
func NewMsgServer(k Keeper) types.MsgServer {
	return msgServer{keeper: k}
}

// InitializeRouteConfig creates exactly one disabled, paused bridge route.
// The message has no source chain field: the route's Cronos source chain ID is
// derived from this chain's ID (types.DefaultSourceChainID) and stored
// explicitly. It performs no token, bank, reserve, relayer, mint, burn, or
// transfer action.
func (s msgServer) InitializeRouteConfig(goCtx context.Context, req *types.MsgInitializeRouteConfig) (*types.MsgInitializeRouteConfigResponse, error) {
	if req == nil {
		return nil, errorsmod.Wrap(types.ErrEmptyRequest, "initial route configuration")
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := sdk.ValidateAuthority(ctx, s.keeper.authority, req.Authority); err != nil {
		return nil, err
	}
	if err := req.ValidateBasic(); err != nil {
		return nil, err
	}
	if _, found, err := s.keeper.GetRouteConfig(ctx); err != nil {
		return nil, err
	} else if found {
		return nil, types.ErrRouteAlreadyInitialized
	}
	config := req.RouteConfig()
	config.SourceChainID = types.DefaultSourceChainID(ctx.ChainID())
	if err := s.keeper.SetRouteConfig(ctx, config); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(RouteState{Paused: true})
	if err != nil {
		return nil, err
	}
	ctx.KVStore(s.keeper.storeKey).Set(routeStateKey, encoded)
	s.keeper.setSignerSetVersion(ctx, 1)
	ctx.EventManager().EmitEvent(sdk.NewEvent("bridge_route_initialized", sdk.NewAttribute("route_id", config.RouteID), sdk.NewAttribute("source_chain_id", config.SourceChainID), sdk.NewAttribute("enabled", "false"), sdk.NewAttribute("paused", "true")))
	return &types.MsgInitializeRouteConfigResponse{}, nil
}

// EmergencyPauseRoute applies a guardian-signed pause and changes no other
// route configuration or asset state. On a route that is already paused it
// succeeds, consumes the pause ID and reports already_paused=true.
func (s msgServer) EmergencyPauseRoute(goCtx context.Context, req *types.MsgEmergencyPauseRoute) (*types.MsgEmergencyPauseRouteResponse, error) {
	if req == nil {
		return nil, errorsmod.Wrap(types.ErrEmptyRequest, "emergency pause")
	}
	if err := req.ValidateBasic(); err != nil {
		return nil, err
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	// The stored configuration is read without its full validation: a pause
	// needs only the route ID and the guardian (see PauseRoute), and must
	// stay possible when another field fails a stricter rule.
	config, found, err := s.keeper.unvalidatedRouteConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrRouteDisabled
	}
	alreadyPaused, err := s.keeper.pauseRoute(ctx, config, req.Action(), req.GuardianSignature)
	if err != nil {
		return nil, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent("bridge_route_paused",
		sdk.NewAttribute("route_id", config.RouteID),
		sdk.NewAttribute("nonce", fmt.Sprintf("%d", req.Nonce)),
		sdk.NewAttribute("already_paused", fmt.Sprintf("%t", alreadyPaused))))
	return &types.MsgEmergencyPauseRouteResponse{}, nil
}

// ResumeRoute applies a time-bounded 2-of-3 approval and clears only Paused.
func (s msgServer) ResumeRoute(goCtx context.Context, req *types.MsgResumeRoute) (*types.MsgResumeRouteResponse, error) {
	if req == nil {
		return nil, errorsmod.Wrap(types.ErrEmptyRequest, "route resume")
	}
	if err := req.ValidateBasic(); err != nil {
		return nil, err
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	config, found, err := s.keeper.GetRouteConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrRouteDisabled
	}
	payloadHash, err := RouteStatePayloadHash(config, RouteState{Paused: false})
	if err != nil {
		return nil, err
	}
	action := req.Action(common.BytesToHash(payloadHash[:]).Hex())
	if err := s.keeper.ResumeRoute(ctx, config, action, req.Signatures); err != nil {
		return nil, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent("bridge_route_resumed", sdk.NewAttribute("route_id", config.RouteID), sdk.NewAttribute("nonce", fmt.Sprintf("%d", req.Nonce))))
	return &types.MsgResumeRouteResponse{}, nil
}

// UpdateRouteConfig applies an exact configuration approved by two current
// signers. Administration never mints, burns, reserves, or transfers assets.
func (s msgServer) UpdateRouteConfig(goCtx context.Context, req *types.MsgUpdateRouteConfig) (*types.MsgUpdateRouteConfigResponse, error) {
	if req == nil {
		return nil, errorsmod.Wrap(types.ErrEmptyRequest, "route configuration update")
	}
	if err := req.ValidateBasic(); err != nil {
		return nil, err
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	current, found, err := s.keeper.GetRouteConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrRouteDisabled
	}
	next := req.RouteConfig()
	// The source chain is immutable and not part of the message; the signed
	// payload hash covers the configuration including the preserved value.
	next.SourceChainID = current.SourceChainID
	payloadHash, err := types.RouteConfigPayloadHash(next)
	if err != nil {
		return nil, err
	}
	action := req.Action(common.BytesToHash(payloadHash[:]).Hex())
	if err := s.keeper.ApplyRouteConfigUpdate(ctx, current, action, next, req.Signatures); err != nil {
		return nil, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"bridge_route_config_updated",
		sdk.NewAttribute("route_id", next.RouteID),
		sdk.NewAttribute("enabled", fmt.Sprintf("%t", next.Enabled)),
		sdk.NewAttribute("nonce", fmt.Sprintf("%d", req.Nonce)),
	))
	return &types.MsgUpdateRouteConfigResponse{}, nil
}

// SubmitAttestation validates and settles one inbound Cronos transfer.
func (s msgServer) SubmitAttestation(goCtx context.Context, req *types.MsgSubmitAttestation) (*types.MsgSubmitAttestationResponse, error) {
	if req == nil {
		return nil, errorsmod.Wrap(types.ErrEmptyRequest, "attestation submission")
	}
	if err := req.ValidateBasic(); err != nil {
		return nil, err
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	config, found, err := s.keeper.GetRouteConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrRouteDisabled
	}

	attestation := req.Attestation()
	if attestation.Direction != types.DirectionCronosToXitcoin {
		return nil, ErrSettlementDirection
	}
	id, err := s.keeper.AdmitAttestation(ctx, config, attestation, req.Signatures)
	if err != nil {
		return nil, err
	}
	// Matured outbound commissions are paid on the way (bounded, never
	// failing the transfer); see ReleaseMaturedOutboundFees.
	s.keeper.releaseMaturedFeesQuietly(ctx)
	quote, err := s.keeper.settleInbound(ctx, config, attestation)
	if err != nil {
		return nil, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"bridge_inbound_settled",
		sdk.NewAttribute("attestation_id", hex.EncodeToString(id[:])),
		sdk.NewAttribute("source_chain_id", attestation.SourceChainID),
		sdk.NewAttribute("source_ref", attestation.SourceRef),
		sdk.NewAttribute("route_id", config.RouteID),
		sdk.NewAttribute("destination", attestation.Destination),
		sdk.NewAttribute("amount", attestation.Amount),
		sdk.NewAttribute("fee", quote.Fee.String()),
		sdk.NewAttribute("recipient_amount", quote.Net.String()),
	))
	return &types.MsgSubmitAttestationResponse{AttestationId: hex.EncodeToString(id[:])}, nil
}

func (s msgServer) InitiateOutboundTransfer(goCtx context.Context, req *types.MsgInitiateOutboundTransfer) (*types.MsgInitiateOutboundTransferResponse, error) {
	if req == nil {
		return nil, errorsmod.Wrap(types.ErrEmptyRequest, "outbound transfer")
	}
	if err := req.ValidateBasic(); err != nil {
		return nil, err
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	config, found, err := s.keeper.GetRouteConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrRouteDisabled
	}
	if req.RouteId != config.RouteID {
		return nil, ErrAttestationRouteMismatch
	}
	sender, err := sdk.AccAddressFromBech32(req.Sender)
	if err != nil {
		return nil, errorsmod.Wrapf(sdkerrors.ErrInvalidAddress, "invalid sender address: %s", err)
	}
	// The event carries the values the keeper burned and hashed into the
	// request ID, never the raw request strings: the relayer skips an event
	// whose amount or destination is not canonical (xitcoin_outbound_event_skipped
	// alert), so a raw value would leave the burned XTC unreleased. amount
	// is the net amount the Cronos vault must release; gross_amount is what
	// the sender paid and fee the commission.
	s.keeper.releaseMaturedFeesQuietly(ctx)
	id, nonce, err := s.keeper.InitiateOutboundTransfer(ctx, config, sender, req.Destination, req.Amount)
	if err != nil {
		return nil, err
	}
	record, found, err := s.keeper.GetOutboundTransfer(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errorsmod.Wrap(types.ErrSettlementUnavailable, "outbound transfer record missing")
	}
	requestID := hex.EncodeToString(id[:])
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"bridge_outbound_burned",
		sdk.NewAttribute("request_id", requestID),
		sdk.NewAttribute("route_id", config.RouteID),
		sdk.NewAttribute("sender", sender.String()),
		sdk.NewAttribute("destination", record.Destination),
		sdk.NewAttribute("amount", record.Amount),
		sdk.NewAttribute("gross_amount", record.GrossAmount),
		sdk.NewAttribute("fee", record.FeeAmount),
		sdk.NewAttribute("nonce", fmt.Sprintf("%d", nonce)),
	))
	return &types.MsgInitiateOutboundTransferResponse{RequestId: requestID, Nonce: nonce}, nil
}

// UpdateFeeParams replaces the commission parameters; only the bridge
// authority can sign it. Transfers already processed keep the commission
// they paid: it was fixed in their own transaction.
func (s msgServer) UpdateFeeParams(goCtx context.Context, req *types.MsgUpdateFeeParams) (*types.MsgUpdateFeeParamsResponse, error) {
	if req == nil {
		return nil, errorsmod.Wrap(types.ErrEmptyRequest, "commission parameters")
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := sdk.ValidateAuthority(ctx, s.keeper.authority, req.Authority); err != nil {
		return nil, err
	}
	if err := req.ValidateBasic(); err != nil {
		return nil, err
	}
	params, err := req.FeeParams()
	if err != nil {
		return nil, err
	}
	if err := s.keeper.SetFeeParams(ctx, params); err != nil {
		return nil, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent("bridge_fee_params_updated",
		sdk.NewAttribute("fee_bps", fmt.Sprintf("%d", params.FeeBps)),
		sdk.NewAttribute("min_outbound_fee", params.MinOutboundFee),
		sdk.NewAttribute("fee_collector", params.FeeCollector),
	))
	return &types.MsgUpdateFeeParamsResponse{}, nil
}

// CollectOutboundFees pays up to 100 matured outbound commissions to their
// collectors. Anyone can submit it; it moves nothing else.
func (s msgServer) CollectOutboundFees(goCtx context.Context, req *types.MsgCollectOutboundFees) (*types.MsgCollectOutboundFeesResponse, error) {
	if req == nil {
		return nil, errorsmod.Wrap(types.ErrEmptyRequest, "fee collection")
	}
	if err := req.ValidateBasic(); err != nil {
		return nil, err
	}
	count, total, err := s.keeper.ReleaseMaturedOutboundFees(sdk.UnwrapSDKContext(goCtx), maxFeeReleasesPerCollect)
	if err != nil {
		return nil, err
	}
	return &types.MsgCollectOutboundFeesResponse{Count: uint32(count), Amount: total.String()}, nil //nolint:gosec // count <= 100
}
