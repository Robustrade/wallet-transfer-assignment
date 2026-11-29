package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestTransferRequestValidation(t *testing.T) {
	tests := []struct {
		name    string
		request TransferRequest
		wantErr error
	}{
		{
			name: "valid request",
			request: TransferRequest{
				IdempotencyKey: "request-1",
				FromWalletID:   "wallet-a",
				ToWalletID:     "wallet-b",
				Amount:         25,
			},
		},
		{
			name: "blank idempotency key",
			request: TransferRequest{
				FromWalletID: "wallet-a",
				ToWalletID:   "wallet-b",
				Amount:       25,
			},
			wantErr: ErrInvalidIdempotencyKey,
		},
		{
			name: "non-positive amount",
			request: TransferRequest{
				IdempotencyKey: "request-1",
				FromWalletID:   "wallet-a",
				ToWalletID:     "wallet-b",
			},
			wantErr: ErrInvalidAmount,
		},
		{
			name: "blank wallet identifier",
			request: TransferRequest{
				IdempotencyKey: "request-1",
				ToWalletID:     "wallet-b",
				Amount:         25,
			},
			wantErr: ErrInvalidWalletID,
		},
		{
			name: "same source and destination",
			request: TransferRequest{
				IdempotencyKey: "request-1",
				FromWalletID:   "wallet-a",
				ToWalletID:     "wallet-a",
				Amount:         25,
			},
			wantErr: ErrSameWallet,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.request.Validate()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Validate() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestTransferRequestSeparatesIdempotencyKeyFromTransferDetails(t *testing.T) {
	request := TransferRequest{IdempotencyKey: "request-1"}
	if err := request.ValidateIdempotencyKey(); err != nil {
		t.Fatalf("ValidateIdempotencyKey() error = %v", err)
	}
	if err := request.ValidateDetails(); !errors.Is(err, ErrInvalidWalletID) {
		t.Fatalf("ValidateDetails() error = %v, want %v", err, ErrInvalidWalletID)
	}
}

func TestTransferRequestIdempotencyKeyByteLimits(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want error
	}{
		{name: "255 bytes", key: strings.Repeat("a", 255)},
		{name: "256 bytes", key: strings.Repeat("a", 256), want: ErrInvalidIdempotencyKey},
		{name: "multibyte at 254 bytes", key: strings.Repeat("é", 127)},
		{name: "multibyte over limit by bytes", key: strings.Repeat("é", 128), want: ErrInvalidIdempotencyKey},
		{name: "embedded NUL", key: "valid\x00key", want: ErrInvalidIdempotencyKey},
		{name: "whitespace only", key: " \t\n", want: ErrInvalidIdempotencyKey},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := (TransferRequest{IdempotencyKey: tt.key}).ValidateIdempotencyKey()
			if !errors.Is(err, tt.want) {
				t.Fatalf("ValidateIdempotencyKey() error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestTransferRequestRejectsWalletIDNUL(t *testing.T) {
	request := TransferRequest{
		IdempotencyKey: "valid-key",
		FromWalletID:   "wallet\x00id",
		ToWalletID:     "destination",
		Amount:         1,
	}
	if err := request.ValidateDetails(); !errors.Is(err, ErrInvalidWalletID) {
		t.Fatalf("ValidateDetails() error = %v, want %v", err, ErrInvalidWalletID)
	}
}

func TestTransferStateTransitions(t *testing.T) {
	tests := []struct {
		name       string
		from       TransferStatus
		to         TransferStatus
		reason     string
		wantErr    error
		wantStatus TransferStatus
	}{
		{
			name:       "pending to processed",
			from:       TransferStatusPending,
			to:         TransferStatusProcessed,
			wantStatus: TransferStatusProcessed,
		},
		{
			name:       "pending to failed",
			from:       TransferStatusPending,
			to:         TransferStatusFailed,
			reason:     "insufficient funds",
			wantStatus: TransferStatusFailed,
		},
		{
			name:    "failed requires a reason",
			from:    TransferStatusPending,
			to:      TransferStatusFailed,
			wantErr: ErrInvalidTransfer,
		},
		{
			name:    "processed is terminal",
			from:    TransferStatusProcessed,
			to:      TransferStatusPending,
			wantErr: ErrInvalidStateTransition,
		},
		{
			name:    "failed is terminal",
			from:    TransferStatusFailed,
			to:      TransferStatusProcessed,
			reason:  "insufficient funds",
			wantErr: ErrInvalidStateTransition,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transfer := Transfer{Status: tt.from}
			err := transfer.TransitionTo(tt.to, tt.reason)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("TransitionTo() error = %v, want %v", err, tt.wantErr)
			}
			if err == nil && transfer.Status != tt.wantStatus {
				t.Errorf("status = %q, want %q", transfer.Status, tt.wantStatus)
			}
		})
	}
}

func TestTransferValidationRequiresFailureReasonOnlyForFailedState(t *testing.T) {
	tests := []struct {
		name    string
		status  TransferStatus
		reason  string
		wantErr error
	}{
		{name: "pending", status: TransferStatusPending},
		{name: "processed", status: TransferStatusProcessed},
		{name: "failed with reason", status: TransferStatusFailed, reason: "insufficient funds"},
		{name: "failed without reason", status: TransferStatusFailed, wantErr: ErrInvalidTransfer},
		{name: "unknown status", status: "UNKNOWN", wantErr: ErrInvalidTransfer},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transfer := Transfer{
				ID:             "transfer-1",
				IdempotencyKey: "request-1",
				FromWalletID:   "wallet-a",
				ToWalletID:     "wallet-b",
				Amount:         1,
				Status:         tt.status,
				FailureReason:  tt.reason,
			}
			err := transfer.Validate()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Validate() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
