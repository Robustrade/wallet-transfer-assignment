package domain

import (
	"fmt"
	"strings"
)

type Wallet struct {
	ID      string
	Balance int64
}

func (w Wallet) Validate() error {
	if strings.TrimSpace(w.ID) == "" {
		return fmt.Errorf("%w: wallet ID is required", ErrInvalidWalletID)
	}
	if w.Balance < 0 {
		return ErrNegativeBalance
	}
	return nil
}
