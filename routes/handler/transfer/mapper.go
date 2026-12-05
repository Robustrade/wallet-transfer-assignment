package transfer

import (
	"wallet/entity"
)

func mapToTransferResponse(meta entity.TransferMeta) TransferResponse {
	return TransferResponse{
		TransferId:   meta.TransferId,
		FromWalletId: meta.FromWalletId,
		ToWalletId:   meta.ToWalletId,
		Amount:       meta.Amount,
		Status:       meta.Status,
		FailureCode:  meta.FailureCode,
	}
}
