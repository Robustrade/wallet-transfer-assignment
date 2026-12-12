package com.wallet.transfer.dto;

public record WalletBalanceResponse(
        String walletId,
        long balance
) {
}
