package types

import "encoding/binary"

const (
	ModuleName = "bridge"
	StoreKey   = ModuleName
)

// Store layout. The values are part of the consensus state and are read
// directly by the raw-store CLI queries and by off-chain reconciliation.
var (
	// KeyProcessedAttestationPrefix || SourceDepositKey marks a consumed
	// source deposit (see Attestation.ID).
	KeyProcessedAttestationPrefix = []byte{0x01}
	// KeyRouteConfig holds the JSON-encoded RouteConfig.
	KeyRouteConfig = []byte{0x02}
	// KeyInboundDailyUsagePrefix || sha256(route ID) || big-endian UTC day
	// holds the inbound (mint) usage of the daily limit. Before the
	// xitcoin-bridge-hardening-v3 upgrade it counted mints and burns together.
	KeyInboundDailyUsagePrefix = []byte{0x03}
	// 0x04 held v1 processed control-action IDs; v2 uses KeyControlNonce.
	// KeyRouteState holds the JSON-encoded route state ({"paused":bool}).
	KeyRouteState = []byte{0x05}
	// 0x06 is the processed guardian-pause prefix (keeper).
	// KeyOutstandingAmount holds the big-endian unsigned outstanding amount.
	KeyOutstandingAmount = []byte{0x07}
	KeyOutboundNonce     = []byte{0x08}
	// KeyControlNonce holds the last applied control nonce (8 bytes, big-endian).
	KeyControlNonce = []byte{0x09}
	// KeyAttestationRecordPrefix || attestation ID holds the protobuf-encoded
	// AttestationRecord written by the transaction that processed it.
	KeyAttestationRecordPrefix = []byte{0x0a}
	// KeyOutboundTransferPrefix || request ID holds the protobuf-encoded
	// OutboundTransferRecord written by the burning transaction.
	KeyOutboundTransferPrefix = []byte{0x0b}
	// KeySignerSetVersion holds the version of the configured bridge signer
	// set (8 bytes, big-endian).
	KeySignerSetVersion = []byte{0x0c}
	// KeyOutboundDailyUsagePrefix || sha256(route ID) || big-endian UTC day
	// holds the outbound (burn) usage of the daily limit, from the
	// xitcoin-bridge-hardening-v3 upgrade.
	KeyOutboundDailyUsagePrefix = []byte{0x0d}
	// KeyCronosEndpoints holds the JSON-encoded CronosEndpoints (the Cronos
	// vault and XTC token addresses refused as outbound destinations).
	KeyCronosEndpoints = []byte{0x0e}
	// KeyFeeParams holds the JSON-encoded FeeParams (bridge commission).
	KeyFeeParams = []byte{0x0f}
	// KeyOutboundFeeEscrow prefixes the held outbound commissions:
	// 0x10 || matures_unix (8 bytes, big endian) || request ID.
	KeyOutboundFeeEscrow = []byte{0x10}
)

// OutboundFeeEscrowKey orders the held commissions by maturity.
func OutboundFeeEscrowKey(maturesUnix int64, requestID [32]byte) []byte {
	key := make([]byte, 0, 1+8+32)
	key = append(key, KeyOutboundFeeEscrow...)
	key = binary.BigEndian.AppendUint64(key, uint64(maturesUnix)) //nolint:gosec // block times are positive
	return append(key, requestID[:]...)
}

// AttestationRecordKey returns the store key of the record of an attestation.
func AttestationRecordKey(id [32]byte) []byte {
	return append(append([]byte{}, KeyAttestationRecordPrefix...), id[:]...)
}

// OutboundTransferKey returns the store key of the record of an outbound
// request.
func OutboundTransferKey(id [32]byte) []byte {
	return append(append([]byte{}, KeyOutboundTransferPrefix...), id[:]...)
}
