package com.wallet.transfer.dto;

import jakarta.validation.constraints.NotBlank;
import jakarta.validation.constraints.Positive;

public record TransferRequest(
        @NotBlank(message = "Idempotency key is required")
        String idempotencyKey,

        @NotBlank(message = "Source wallet ID is required")
        String fromWalletId,

        @NotBlank(message = "Destination wallet ID is required")
        String toWalletId,

        @Positive(message = "Amount must be positive")
        long amount
) {
}
