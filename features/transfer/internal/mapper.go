package internal

import (
	"wallet/entity"
)

func mapToTransferMeta(tr entity.DBTransfer, replayed bool) entity.TransferMeta {
	meta := entity.TransferMeta{
		TransferId:   tr.Id,
		FromWalletId: tr.FromWalletId,
		ToWalletId:   tr.ToWalletId,
		Amount:       tr.Amount,
		Status:       tr.Status,
		Replayed:     replayed,
	}
	if tr.FailureCode != nil {
		meta.FailureCode = *tr.FailureCode
	}

	return meta
}
