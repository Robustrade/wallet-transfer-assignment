package com.wallet.transfer.controller;

import com.wallet.transfer.dto.WalletBalanceResponse;
import com.wallet.transfer.service.TransferService;
import lombok.RequiredArgsConstructor;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.RestController;

@RestController
@RequiredArgsConstructor
public class WalletController {

    private final TransferService transferService;

    @GetMapping("/wallets/{id}/balance")
    public ResponseEntity<WalletBalanceResponse> getBalance(@PathVariable String id) {
        return ResponseEntity.ok(transferService.getWalletBalance(id));
    }
}
