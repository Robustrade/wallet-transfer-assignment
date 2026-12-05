package entity

import (
	"time"
)

type DBWallet struct {
	Id        string
	Balance   int64
	CreatedAt time.Time
	UpdatedAt time.Time
}
