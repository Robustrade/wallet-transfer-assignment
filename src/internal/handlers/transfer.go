package handlers

import (
	"errors"

	"wallet-transfer-assignment/internal/domain"
	"wallet-transfer-assignment/internal/usecase"

	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog/log"
)

func NewTransferHandler(t usecase.TransferService) *TransferHandler {
	return &TransferHandler{t}
}

func (h *TransferHandler) RegisterRoutes(router fiber.Router) {
	router.Post("/", h.Transfer)
}

func (h *TransferHandler) Transfer(c fiber.Ctx) error {
	req := domain.TransferReq{}
	if err := c.Bind().Body(&req); err != nil {
		log.Error().Ctx(c.Context()).Err(err).Msg("Body parsing failed.")
		return c.Status(fiber.StatusUnprocessableEntity).JSON(map[string]string{"msg": "JSON validation error"})
	}

	if len(req.IdempotencyKey) == 0 || len(req.IdempotencyKey) > 100 {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(map[string]string{"msg": "idempotencyKey must be between 1 and 100 characters."})
	}

	if req.FromWalletID == req.ToWalletID {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"msg": "Tranfer between same wallets not allowed."})
	}

	if req.Amount <= 0 {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"msg": "amount should positive."})
	}

	t, err := h.t.Transfer(c.Context(), req)
	if err != nil {
		if errors.Is(err, domain.ErrInsufficientFunds) {
			return c.Status(fiber.StatusBadRequest).JSON(map[string]string{"msg": "insufficient fund"})
		}
		if errors.Is(err, domain.ErrWalletNonExistent) {
			return c.Status(fiber.StatusBadRequest).JSON(map[string]string{"msg": "one or more wallet does not exist."})
		}
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{})
	}
	return c.Status(fiber.StatusOK).JSON(t)
}
