package router

import "github.com/gin-gonic/gin"

func NewRouter(transfers TransferService) *gin.Engine {
	transfer := &transferHandler{service: transfers}

	r := gin.Default()
	r.POST(transfersPath, transfer.makeTransfer)
	return r
}
