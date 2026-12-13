package com.wallet.transfer.service;

import com.wallet.transfer.domain.*;
import com.wallet.transfer.dto.TransferRequest;
import com.wallet.transfer.dto.TransferResponse;
import com.wallet.transfer.dto.WalletBalanceResponse;
import com.wallet.transfer.exception.DuplicateTransferException;
import com.wallet.transfer.exception.TransferNotFoundException;
import com.wallet.transfer.exception.WalletNotFoundException;
import com.wallet.transfer.repository.LedgerEntryRepository;
import com.wallet.transfer.repository.TransferRepository;
import com.wallet.transfer.repository.WalletRepository;
import lombok.RequiredArgsConstructor;
import lombok.extern.slf4j.Slf4j;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

import java.util.Optional;
import java.util.UUID;

@Service
@RequiredArgsConstructor
@Slf4j
public class TransferService {

    private final WalletRepository walletRepository;
    private final TransferRepository transferRepository;
    private final LedgerEntryRepository ledgerEntryRepository;

    @Transactional
    public TransferResponse createTransfer(TransferRequest request) {
        if (request.fromWalletId().equals(request.toWalletId())) {
            throw new IllegalArgumentException("Cannot transfer to the same wallet");
        }

        // Idempotency check: return cached result if this key was already processed
        Optional<Transfer> existing = transferRepository.findByIdempotencyKey(request.idempotencyKey());
        if (existing.isPresent()) {
            Transfer t = existing.get();
            if (!t.matchesRequest(request.fromWalletId(), request.toWalletId(), request.amount())) {
                throw new DuplicateTransferException(
                        "Idempotency key '" + request.idempotencyKey() + "' already used with different parameters");
            }
            log.info("Idempotent replay for key={}, transferId={}", request.idempotencyKey(), t.getId());
            return toResponse(t);
        }

        // Create transfer in PENDING state.
        // saveAndFlush triggers immediate INSERT so the unique constraint on idempotency_key
        // is checked now rather than at commit time — this lets concurrent duplicates fail fast.
        Transfer transfer = new Transfer();
        transfer.setIdempotencyKey(request.idempotencyKey());
        transfer.setFromWalletId(request.fromWalletId());
        transfer.setToWalletId(request.toWalletId());
        transfer.setAmount(request.amount());
        transfer.setStatus(TransferStatus.PENDING);
        transfer = transferRepository.saveAndFlush(transfer);

        // Lock wallets in sorted ID order to prevent deadlocks.
        // Two concurrent transfers involving the same wallets always acquire locks
        // in the same order, eliminating circular-wait conditions.
        String firstId, secondId;
        if (request.fromWalletId().compareTo(request.toWalletId()) < 0) {
            firstId = request.fromWalletId();
            secondId = request.toWalletId();
        } else {
            firstId = request.toWalletId();
            secondId = request.fromWalletId();
        }

        Wallet first = walletRepository.findByIdForUpdate(firstId)
                .orElseThrow(() -> new WalletNotFoundException(firstId));
        Wallet second = walletRepository.findByIdForUpdate(secondId)
                .orElseThrow(() -> new WalletNotFoundException(secondId));

        Wallet fromWallet = first.getId().equals(request.fromWalletId()) ? first : second;
        Wallet toWallet = first.getId().equals(request.toWalletId()) ? first : second;

        // Insufficient funds: mark FAILED and commit — the idempotency key is consumed
        // so retries with the same key return this FAILED result.
        if (!fromWallet.hasSufficientFunds(request.amount())) {
            transfer.setStatus(TransferStatus.FAILED);
            transfer.setFailureReason("Insufficient funds in wallet " + fromWallet.getId());
            transferRepository.save(transfer);
            log.info("Transfer failed: insufficient funds. key={}, walletId={}, balance={}, requested={}",
                    request.idempotencyKey(), fromWallet.getId(), fromWallet.getBalance(), request.amount());
            return toResponse(transfer);
        }

        // Overflow check: reject if crediting would overflow destination balance
        if (!toWallet.canAccept(request.amount())) {
            transfer.setStatus(TransferStatus.FAILED);
            transfer.setFailureReason("Transfer would overflow destination wallet " + toWallet.getId());
            transferRepository.save(transfer);
            log.info("Transfer failed: destination overflow. key={}, walletId={}, balance={}, amount={}",
                    request.idempotencyKey(), toWallet.getId(), toWallet.getBalance(), request.amount());
            return toResponse(transfer);
        }

        // Execute the transfer: debit source, credit destination
        fromWallet.debit(request.amount());
        toWallet.credit(request.amount());
        walletRepository.save(fromWallet);
        walletRepository.save(toWallet);

        // Double-entry ledger: every transfer produces exactly two entries
        ledgerEntryRepository.save(new LedgerEntry(
                fromWallet.getId(), transfer.getId(), EntryType.DEBIT, request.amount()));
        ledgerEntryRepository.save(new LedgerEntry(
                toWallet.getId(), transfer.getId(), EntryType.CREDIT, request.amount()));

        // Finalize
        transfer.setStatus(TransferStatus.PROCESSED);
        transfer = transferRepository.save(transfer);

        log.info("Transfer completed: key={}, id={}, {}→{}, amount={}",
                request.idempotencyKey(), transfer.getId(),
                request.fromWalletId(), request.toWalletId(), request.amount());

        return toResponse(transfer);
    }

    @Transactional(readOnly = true)
    public TransferResponse getTransfer(UUID id) {
        Transfer transfer = transferRepository.findById(id)
                .orElseThrow(() -> new TransferNotFoundException("Transfer not found: " + id));
        return toResponse(transfer);
    }

    @Transactional(readOnly = true)
    public WalletBalanceResponse getWalletBalance(String walletId) {
        Wallet wallet = walletRepository.findById(walletId)
                .orElseThrow(() -> new WalletNotFoundException(walletId));
        return new WalletBalanceResponse(wallet.getId(), wallet.getBalance());
    }

    private TransferResponse toResponse(Transfer t) {
        return new TransferResponse(
                t.getId(),
                t.getIdempotencyKey(),
                t.getFromWalletId(),
                t.getToWalletId(),
                t.getAmount(),
                t.getStatus(),
                t.getFailureReason(),
                t.getCreatedAt()
        );
    }
}
