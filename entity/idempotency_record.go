package entity

import (
	"time"
)

type DBIdempotencyRecord struct {
	Key              string
	TransferId       string
	RequestSignature string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}
