package account

import "github.com/google/uuid"

type WalletAccount struct {
	AccountID  uuid.UUID `json:"account_id"`
	Balance    uint64    `json:"balance"`
	Status     string    `json:"status"`
	CustomerID uuid.UUID `json:"customer_id"`
}

func GetCustomerAccount() {

}
