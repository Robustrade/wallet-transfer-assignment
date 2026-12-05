package entity

import (
	"time"
)

type DBLedgerEntryType string

const (
	LedgerEntryDebit  DBLedgerEntryType = "DEBIT"
	LedgerEntryCredit DBLedgerEntryType = "CREDIT"
)

type DBLedgerEntry struct {
	Id                string
	TransferId        string
	WalletId          string
	Type              DBLedgerEntryType
	AmountPaise       int64
	BalanceAfterPaise int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
}
