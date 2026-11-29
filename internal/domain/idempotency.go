package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type IdempotencyRecord struct {
	Key            string
	RequestPayload json.RawMessage
	ResponseStatus *int
	ResponseBody   json.RawMessage
	CompletedAt    *time.Time
}

func (r *IdempotencyRecord) Complete(status int, body json.RawMessage, completedAt time.Time) error {
	if r.CompletedAt != nil {
		return ErrIdempotencyRecordCompleted
	}
	if r.ResponseStatus != nil || len(r.ResponseBody) != 0 {
		return ErrInvalidIdempotencyRecord
	}
	if err := r.Validate(); err != nil {
		return err
	}
	if status < 100 || status > 599 || len(body) == 0 || !json.Valid(body) || completedAt.IsZero() {
		return ErrInvalidIdempotencyRecord
	}

	response := status
	responseBody := append(json.RawMessage(nil), body...)
	completed := completedAt
	r.ResponseStatus = &response
	r.ResponseBody = responseBody
	r.CompletedAt = &completed
	return nil
}

func (r IdempotencyRecord) Validate() error {
	if strings.TrimSpace(r.Key) == "" || len(r.RequestPayload) == 0 || !json.Valid(r.RequestPayload) {
		return fmt.Errorf("%w: key and valid request payload are required", ErrInvalidIdempotencyRecord)
	}

	reserved := r.ResponseStatus == nil && len(r.ResponseBody) == 0 && r.CompletedAt == nil
	if reserved {
		return nil
	}
	if r.ResponseStatus == nil || *r.ResponseStatus < 100 || *r.ResponseStatus > 599 ||
		len(r.ResponseBody) == 0 || !json.Valid(r.ResponseBody) || r.CompletedAt == nil || r.CompletedAt.IsZero() {
		return ErrInvalidIdempotencyRecord
	}
	return nil
}
