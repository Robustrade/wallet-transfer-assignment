package com.wallet.transfer.dto;

import jakarta.validation.constraints.NotBlank;
import jakarta.validation.constraints.Positive;
import jakarta.validation.constraints.Size;

public record TransferRequest(
        @NotBlank(message = "Idempotency key is required")
        @Size(max = 255, message = "Idempotency key must not exceed 255 characters")
        String idempotencyKey,

        @NotBlank(message = "Source wallet ID is required")
        @Size(max = 50, message = "Wallet ID must not exceed 50 characters")
        String fromWalletId,

        @NotBlank(message = "Destination wallet ID is required")
        @Size(max = 50, message = "Wallet ID must not exceed 50 characters")
        String toWalletId,

        @Positive(message = "Amount must be positive")
        long amount
) {
}
