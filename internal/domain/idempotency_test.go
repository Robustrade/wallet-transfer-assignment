package domain

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestIdempotencyRecordReservationAndCompletion(t *testing.T) {
	record := IdempotencyRecord{
		Key:            "request-1",
		RequestPayload: json.RawMessage(`{"amount":25}`),
	}
	if err := record.Validate(); err != nil {
		t.Fatalf("reservation Validate() error = %v", err)
	}

	response := json.RawMessage(`{"status":"PROCESSED"}`)
	completedAt := time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)
	if err := record.Complete(201, response, completedAt); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if err := record.Validate(); err != nil {
		t.Fatalf("completed Validate() error = %v", err)
	}
	if err := record.Complete(201, response, completedAt); !errors.Is(err, ErrIdempotencyRecordCompleted) {
		t.Fatalf("second Complete() error = %v, want %v", err, ErrIdempotencyRecordCompleted)
	}
}

func TestIdempotencyRecordRejectsPartialCompletion(t *testing.T) {
	status := 201
	record := IdempotencyRecord{
		Key:            "request-1",
		RequestPayload: json.RawMessage(`{"amount":25}`),
		ResponseStatus: &status,
	}

	if err := record.Validate(); !errors.Is(err, ErrInvalidIdempotencyRecord) {
		t.Fatalf("Validate() error = %v, want %v", err, ErrInvalidIdempotencyRecord)
	}
}
