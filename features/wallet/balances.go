package wallet

import (
	"math"
	"wallet/entity"
)

// ClosingBalances assumes both wallet rows are locked by the caller.
func ClosingBalances(from, to, amount int64) (sender, recipient int64, sufficient bool, err error) {
	if amount <= 0 {
		return 0, 0, false, entity.ErrInvalidRequest
	}
	if from < amount {
		return from, to, false, nil
	}
	if to > math.MaxInt64-amount {
		return from, to, false, entity.ErrBalanceOverflow
	}
	return from - amount, to + amount, true, nil
}
