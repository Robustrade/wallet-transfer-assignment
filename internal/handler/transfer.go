package handler

import (
	"net/http"

	"wallet-transfer-service/internal/domain"
	"wallet-transfer-service/internal/service"

	"github.com/gin-gonic/gin"
)

type TransferHandler struct {
	service *service.TransferService
}

func NewTransferHandler(s *service.TransferService) *TransferHandler {
	return &TransferHandler{service: s}
}

func (h *TransferHandler) CreateTransfer(c *gin.Context) {
	var req domain.CreateTransferRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, domain.APIError{Error: "invalid request: " + err.Error()})
		return
	}

	response, status, err := h.service.Create(c.Request.Context(), req)
	if err != nil {
		c.JSON(status, domain.APIError{Error: err.Error()})
		return
	}
	c.JSON(status, response)
}
