package com.wallet.transfer.integration;

import com.wallet.transfer.domain.EntryType;
import com.wallet.transfer.domain.TransferStatus;
import com.wallet.transfer.domain.Wallet;
import com.wallet.transfer.dto.ErrorResponse;
import com.wallet.transfer.dto.TransferRequest;
import com.wallet.transfer.dto.TransferResponse;
import com.wallet.transfer.dto.WalletBalanceResponse;
import com.wallet.transfer.repository.LedgerEntryRepository;
import com.wallet.transfer.repository.TransferRepository;
import com.wallet.transfer.repository.WalletRepository;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.boot.test.web.client.TestRestTemplate;
import org.springframework.http.HttpStatus;
import org.springframework.http.ResponseEntity;

import java.util.*;
import java.util.concurrent.*;
import java.util.Map;

import static org.assertj.core.api.Assertions.assertThat;

/**
 * Integration tests against a real PostgreSQL instance.
 * Requires: docker compose up -d --wait
 *
 * Note: Testcontainers is included as a dependency and would be preferred for
 * fully isolated tests. However, docker-java 3.4.x has an API version
 * incompatibility with Docker Desktop 29.x (minimum API 1.40 vs client 1.32).
 * Using docker-compose PostgreSQL as a pragmatic alternative until the
 * Testcontainers/docker-java ecosystem catches up.
 */
@SpringBootTest(webEnvironment = SpringBootTest.WebEnvironment.RANDOM_PORT)
class TransferIntegrationTest {

    @Autowired
    TestRestTemplate restTemplate;

    @Autowired
    WalletRepository walletRepository;

    @Autowired
    TransferRepository transferRepository;

    @Autowired
    LedgerEntryRepository ledgerEntryRepository;

    @BeforeEach
    void setUp() {
        ledgerEntryRepository.deleteAll();
        transferRepository.deleteAll();
        walletRepository.deleteAll();

        walletRepository.saveAll(List.of(
                new Wallet("wallet_1", 1000),
                new Wallet("wallet_2", 500),
                new Wallet("wallet_3", 0)
        ));
    }

    // ---- Basic Transfer ----

    @Test
    void successfulTransfer() {
        var request = new TransferRequest("key-1", "wallet_1", "wallet_2", 100);
        var response = restTemplate.postForEntity("/transfers", request, TransferResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.OK);
        assertThat(response.getBody()).isNotNull();
        assertThat(response.getBody().status()).isEqualTo(TransferStatus.PROCESSED);
        assertThat(response.getBody().amount()).isEqualTo(100);
        assertThat(response.getBody().fromWalletId()).isEqualTo("wallet_1");
        assertThat(response.getBody().toWalletId()).isEqualTo("wallet_2");

        // Verify balances updated correctly
        assertThat(walletRepository.findById("wallet_1").get().getBalance()).isEqualTo(900);
        assertThat(walletRepository.findById("wallet_2").get().getBalance()).isEqualTo(600);
    }

    @Test
    void transferUpdatesBalancesCorrectly() {
        // Multiple sequential transfers
        restTemplate.postForEntity("/transfers",
                new TransferRequest("t1", "wallet_1", "wallet_2", 200), TransferResponse.class);
        restTemplate.postForEntity("/transfers",
                new TransferRequest("t2", "wallet_2", "wallet_1", 50), TransferResponse.class);
        restTemplate.postForEntity("/transfers",
                new TransferRequest("t3", "wallet_1", "wallet_3", 100), TransferResponse.class);

        assertThat(walletRepository.findById("wallet_1").get().getBalance()).isEqualTo(750);  // 1000 - 200 + 50 - 100
        assertThat(walletRepository.findById("wallet_2").get().getBalance()).isEqualTo(650);  // 500 + 200 - 50
        assertThat(walletRepository.findById("wallet_3").get().getBalance()).isEqualTo(100);  // 0 + 100
    }

    // ---- Idempotency ----

    @Test
    void idempotentReplay_sameKeyAndParams_returnsSameResult() {
        var request = new TransferRequest("key-idem", "wallet_1", "wallet_2", 100);

        var first = restTemplate.postForEntity("/transfers", request, TransferResponse.class);
        var second = restTemplate.postForEntity("/transfers", request, TransferResponse.class);

        assertThat(first.getStatusCode()).isEqualTo(HttpStatus.OK);
        assertThat(second.getStatusCode()).isEqualTo(HttpStatus.OK);
        assertThat(first.getBody().id()).isEqualTo(second.getBody().id());

        // Balance should reflect only ONE transfer
        assertThat(walletRepository.findById("wallet_1").get().getBalance()).isEqualTo(900);
        assertThat(walletRepository.findById("wallet_2").get().getBalance()).isEqualTo(600);

        // Only one transfer record and two ledger entries should exist
        assertThat(transferRepository.count()).isEqualTo(1);
        assertThat(ledgerEntryRepository.count()).isEqualTo(2);
    }

    @Test
    void idempotencyConflict_sameKeyDifferentParams_returns409() {
        restTemplate.postForEntity("/transfers",
                new TransferRequest("key-conflict", "wallet_1", "wallet_2", 100), TransferResponse.class);

        var conflicting = restTemplate.postForEntity("/transfers",
                new TransferRequest("key-conflict", "wallet_1", "wallet_2", 200), ErrorResponse.class);

        assertThat(conflicting.getStatusCode()).isEqualTo(HttpStatus.CONFLICT);
    }

    @Test
    void idempotentReplay_failedTransfer_returnsSameFailure() {
        var request = new TransferRequest("key-fail-replay", "wallet_3", "wallet_1", 100);

        var first = restTemplate.postForEntity("/transfers", request, TransferResponse.class);
        var second = restTemplate.postForEntity("/transfers", request, TransferResponse.class);

        assertThat(first.getStatusCode()).isEqualTo(HttpStatus.UNPROCESSABLE_ENTITY);
        assertThat(second.getStatusCode()).isEqualTo(HttpStatus.UNPROCESSABLE_ENTITY);
        assertThat(first.getBody().id()).isEqualTo(second.getBody().id());
        assertThat(first.getBody().status()).isEqualTo(TransferStatus.FAILED);
    }

    // ---- Validation & Errors ----

    @Test
    void insufficientFunds_returnsFailed() {
        var request = new TransferRequest("key-insuf", "wallet_3", "wallet_1", 100);
        var response = restTemplate.postForEntity("/transfers", request, TransferResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.UNPROCESSABLE_ENTITY);
        assertThat(response.getBody().status()).isEqualTo(TransferStatus.FAILED);
        assertThat(response.getBody().failureReason()).contains("Insufficient funds");

        // No ledger entries for failed transfer
        assertThat(ledgerEntryRepository.count()).isEqualTo(0);
    }

    @Test
    void walletNotFound_returns404() {
        var request = new TransferRequest("key-notfound", "nonexistent", "wallet_2", 100);
        var response = restTemplate.postForEntity("/transfers", request, ErrorResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.NOT_FOUND);
    }

    @Test
    void walletNotFound_doesNotConsumeIdempotencyKey() {
        // First attempt: wallet not found
        restTemplate.postForEntity("/transfers",
                new TransferRequest("key-retry", "nonexistent", "wallet_2", 100), ErrorResponse.class);

        // Create the missing wallet
        walletRepository.save(new Wallet("nonexistent", 500));

        // Retry with same key: should succeed now (key was not consumed)
        var response = restTemplate.postForEntity("/transfers",
                new TransferRequest("key-retry", "nonexistent", "wallet_2", 100), TransferResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.OK);
        assertThat(response.getBody().status()).isEqualTo(TransferStatus.PROCESSED);
    }

    @Test
    void selfTransfer_returns400() {
        var request = new TransferRequest("key-self", "wallet_1", "wallet_1", 100);
        var response = restTemplate.postForEntity("/transfers", request, ErrorResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.BAD_REQUEST);
    }

    @Test
    void invalidAmount_returns400() {
        var request = new TransferRequest("key-zero", "wallet_1", "wallet_2", 0);
        var response = restTemplate.postForEntity("/transfers", request, ErrorResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.BAD_REQUEST);
    }

    @Test
    void missingFields_returns400() {
        var request = new TransferRequest("", "wallet_1", "wallet_2", 100);
        var response = restTemplate.postForEntity("/transfers", request, ErrorResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.BAD_REQUEST);
    }

    // ---- Ledger Correctness ----

    @Test
    void ledgerProducesExactlyTwoEntriesPerTransfer() {
        restTemplate.postForEntity("/transfers",
                new TransferRequest("key-ledger", "wallet_1", "wallet_2", 100), TransferResponse.class);

        var entries = ledgerEntryRepository.findAll();
        assertThat(entries).hasSize(2);

        var debit = entries.stream().filter(e -> e.getType() == EntryType.DEBIT).findFirst().orElseThrow();
        var credit = entries.stream().filter(e -> e.getType() == EntryType.CREDIT).findFirst().orElseThrow();

        assertThat(debit.getWalletId()).isEqualTo("wallet_1");
        assertThat(debit.getAmount()).isEqualTo(100);
        assertThat(credit.getWalletId()).isEqualTo("wallet_2");
        assertThat(credit.getAmount()).isEqualTo(100);
        assertThat(debit.getTransferId()).isEqualTo(credit.getTransferId());
    }

    @Test
    void ledgerAlwaysBalances() {
        restTemplate.postForEntity("/transfers",
                new TransferRequest("l1", "wallet_1", "wallet_2", 300), TransferResponse.class);
        restTemplate.postForEntity("/transfers",
                new TransferRequest("l2", "wallet_2", "wallet_3", 100), TransferResponse.class);
        restTemplate.postForEntity("/transfers",
                new TransferRequest("l3", "wallet_1", "wallet_3", 50), TransferResponse.class);

        // 3 successful transfers → 6 ledger entries (2 per transfer)
        assertThat(ledgerEntryRepository.count()).isEqualTo(6);

        // Sum of all credits must equal sum of all debits
        Long ledgerBalance = ledgerEntryRepository.calculateLedgerBalance();
        assertThat(ledgerBalance).isEqualTo(0L);
    }

    // ---- Concurrency ----

    @Test
    void concurrentTransfers_allSucceed_balancesConsistent() throws Exception {
        int threadCount = 10;
        long amountPerTransfer = 100;
        // wallet_1 has 1000, so all 10 transfers of 100 should succeed

        ExecutorService executor = Executors.newFixedThreadPool(threadCount);
        CountDownLatch latch = new CountDownLatch(1);
        List<Future<ResponseEntity<TransferResponse>>> futures = new ArrayList<>();

        for (int i = 0; i < threadCount; i++) {
            final int idx = i;
            futures.add(executor.submit(() -> {
                latch.await();
                return restTemplate.postForEntity("/transfers",
                        new TransferRequest("concurrent-" + idx, "wallet_1", "wallet_2", amountPerTransfer),
                        TransferResponse.class);
            }));
        }

        latch.countDown();

        int successCount = 0;
        for (var future : futures) {
            var response = future.get(30, TimeUnit.SECONDS);
            if (response.getStatusCode() == HttpStatus.OK) {
                successCount++;
            }
        }

        assertThat(successCount).isEqualTo(10);
        assertThat(walletRepository.findById("wallet_1").get().getBalance()).isEqualTo(0);
        assertThat(walletRepository.findById("wallet_2").get().getBalance()).isEqualTo(1500);

        // 10 successful transfers → 20 ledger entries
        assertThat(ledgerEntryRepository.count()).isEqualTo(20);

        Long ledgerBalance = ledgerEntryRepository.calculateLedgerBalance();
        assertThat(ledgerBalance).isEqualTo(0L);

        executor.shutdown();
    }

    @Test
    void concurrentOverspending_noDoubleSpend() throws Exception {
        // wallet_1 has 1000, attempt 15 transfers of 100 — only 10 should succeed
        int threadCount = 15;
        long amountPerTransfer = 100;

        ExecutorService executor = Executors.newFixedThreadPool(threadCount);
        CountDownLatch latch = new CountDownLatch(1);
        List<Future<ResponseEntity<String>>> futures = new ArrayList<>();

        for (int i = 0; i < threadCount; i++) {
            final int idx = i;
            futures.add(executor.submit(() -> {
                latch.await();
                return restTemplate.postForEntity("/transfers",
                        new TransferRequest("overspend-" + idx, "wallet_1", "wallet_2", amountPerTransfer),
                        String.class);
            }));
        }

        latch.countDown();

        int successCount = 0;
        int failCount = 0;
        for (var future : futures) {
            var response = future.get(30, TimeUnit.SECONDS);
            if (response.getStatusCode() == HttpStatus.OK) {
                successCount++;
            } else if (response.getStatusCode() == HttpStatus.UNPROCESSABLE_ENTITY) {
                failCount++;
            }
        }

        assertThat(successCount).isEqualTo(10);
        assertThat(failCount).isEqualTo(5);
        assertThat(walletRepository.findById("wallet_1").get().getBalance()).isEqualTo(0);
        assertThat(walletRepository.findById("wallet_2").get().getBalance()).isEqualTo(1500);

        // 10 successful transfers → 20 ledger entries (5 failed have none)
        assertThat(ledgerEntryRepository.count()).isEqualTo(20);

        // Ledger must still balance
        Long ledgerBalance = ledgerEntryRepository.calculateLedgerBalance();
        assertThat(ledgerBalance).isEqualTo(0L);

        executor.shutdown();
    }

    @Test
    void concurrentDuplicateKeys_onlyOneTransferCreated() throws Exception {
        int threadCount = 5;

        ExecutorService executor = Executors.newFixedThreadPool(threadCount);
        CountDownLatch latch = new CountDownLatch(1);
        List<Future<ResponseEntity<TransferResponse>>> futures = new ArrayList<>();

        for (int i = 0; i < threadCount; i++) {
            futures.add(executor.submit(() -> {
                latch.await();
                return restTemplate.postForEntity("/transfers",
                        new TransferRequest("same-key", "wallet_1", "wallet_2", 100),
                        TransferResponse.class);
            }));
        }

        latch.countDown();

        Set<UUID> transferIds = new HashSet<>();
        for (var future : futures) {
            var response = future.get(30, TimeUnit.SECONDS);
            assertThat(response.getStatusCode()).isEqualTo(HttpStatus.OK);
            transferIds.add(response.getBody().id());
        }

        // All threads should return the same transfer
        assertThat(transferIds).hasSize(1);
        assertThat(transferRepository.count()).isEqualTo(1);
        assertThat(walletRepository.findById("wallet_1").get().getBalance()).isEqualTo(900);

        executor.shutdown();
    }

    @Test
    void concurrentBidirectionalTransfers_noDeadlock() throws Exception {
        // A→B and B→A simultaneously — exercises sorted lock ordering
        int threadCount = 10;
        ExecutorService executor = Executors.newFixedThreadPool(threadCount);
        CountDownLatch latch = new CountDownLatch(1);
        List<Future<ResponseEntity<TransferResponse>>> futures = new ArrayList<>();

        for (int i = 0; i < threadCount; i++) {
            final int idx = i;
            final boolean forward = (idx % 2 == 0);
            String from = forward ? "wallet_1" : "wallet_2";
            String to = forward ? "wallet_2" : "wallet_1";
            futures.add(executor.submit(() -> {
                latch.await();
                return restTemplate.postForEntity("/transfers",
                        new TransferRequest("bidir-" + idx, from, to, 50),
                        TransferResponse.class);
            }));
        }

        latch.countDown();

        // All 10 must succeed — wallet_1 has 1000, wallet_2 has 500,
        // each direction sends 5×50=250, both can fund all outgoing transfers
        for (var future : futures) {
            var response = future.get(30, TimeUnit.SECONDS);
            assertThat(response.getStatusCode()).isEqualTo(HttpStatus.OK);
            assertThat(response.getBody().status()).isEqualTo(TransferStatus.PROCESSED);
        }

        // 5 transfers A→B (5×50=250 out of wallet_1) + 5 transfers B→A (5×50=250 out of wallet_2)
        // wallet_1: 1000 - 250 + 250 = 1000
        // wallet_2: 500 + 250 - 250 = 500
        assertThat(walletRepository.findById("wallet_1").get().getBalance()).isEqualTo(1000);
        assertThat(walletRepository.findById("wallet_2").get().getBalance()).isEqualTo(500);

        // 10 transfers → 10 × 2 = 20 ledger entries
        assertThat(transferRepository.count()).isEqualTo(10);
        assertThat(ledgerEntryRepository.count()).isEqualTo(20);

        // Ledger must balance
        Long ledgerBalance = ledgerEntryRepository.calculateLedgerBalance();
        assertThat(ledgerBalance).isEqualTo(0L);

        executor.shutdown();
    }

    // ---- Overflow Tests ----

    @Test
    void destinationOverflow_returnsFailed() {
        // Set wallet_2 balance near Long.MAX_VALUE
        var wallet2 = walletRepository.findById("wallet_2").get();
        wallet2.setBalance(Long.MAX_VALUE - 50);
        walletRepository.save(wallet2);

        var request = new TransferRequest("key-overflow", "wallet_1", "wallet_2", 100);
        var response = restTemplate.postForEntity("/transfers", request, TransferResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.UNPROCESSABLE_ENTITY);
        assertThat(response.getBody().status()).isEqualTo(TransferStatus.FAILED);
        assertThat(response.getBody().failureReason()).contains("overflow");

        // Balances unchanged, no ledger entries
        assertThat(walletRepository.findById("wallet_1").get().getBalance()).isEqualTo(1000);
        assertThat(walletRepository.findById("wallet_2").get().getBalance()).isEqualTo(Long.MAX_VALUE - 50);
        assertThat(ledgerEntryRepository.count()).isEqualTo(0);
    }

    @Test
    void creditExactlyToMaxValue_succeeds() {
        var wallet2 = walletRepository.findById("wallet_2").get();
        wallet2.setBalance(Long.MAX_VALUE - 100);
        walletRepository.save(wallet2);

        var request = new TransferRequest("key-exact-max", "wallet_1", "wallet_2", 100);
        var response = restTemplate.postForEntity("/transfers", request, TransferResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.OK);
        assertThat(response.getBody().status()).isEqualTo(TransferStatus.PROCESSED);
        assertThat(walletRepository.findById("wallet_2").get().getBalance()).isEqualTo(Long.MAX_VALUE);
    }

    @Test
    void overflowReplay_returnsSameFailure() {
        var wallet2 = walletRepository.findById("wallet_2").get();
        wallet2.setBalance(Long.MAX_VALUE - 50);
        walletRepository.save(wallet2);

        var request = new TransferRequest("key-overflow-replay", "wallet_1", "wallet_2", 100);
        var first = restTemplate.postForEntity("/transfers", request, TransferResponse.class);

        // Change destination balance — replay should still return original FAILED
        wallet2 = walletRepository.findById("wallet_2").get();
        wallet2.setBalance(0);
        walletRepository.save(wallet2);

        var second = restTemplate.postForEntity("/transfers", request, TransferResponse.class);

        assertThat(first.getStatusCode()).isEqualTo(HttpStatus.UNPROCESSABLE_ENTITY);
        assertThat(second.getStatusCode()).isEqualTo(HttpStatus.UNPROCESSABLE_ENTITY);
        assertThat(first.getBody().id()).isEqualTo(second.getBody().id());
    }

    @Test
    void floatingPointAmount_returns400() {
        // Jackson with ACCEPT_FLOAT_AS_INT disabled should reject 100.9
        var response = restTemplate.postForEntity("/transfers",
                Map.of("idempotencyKey", "key-float", "fromWalletId", "wallet_1",
                        "toWalletId", "wallet_2", "amount", 100.9),
                ErrorResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.BAD_REQUEST);
    }

    // ---- Optional: Wallet Balance & Transfer Lookup ----

    @Test
    void getWalletBalance() {
        var response = restTemplate.getForEntity("/wallets/wallet_1/balance", WalletBalanceResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.OK);
        assertThat(response.getBody().walletId()).isEqualTo("wallet_1");
        assertThat(response.getBody().balance()).isEqualTo(1000);
    }

    @Test
    void getTransferById() {
        var createResponse = restTemplate.postForEntity("/transfers",
                new TransferRequest("key-lookup", "wallet_1", "wallet_2", 100), TransferResponse.class);

        UUID transferId = createResponse.getBody().id();
        var response = restTemplate.getForEntity("/transfers/" + transferId, TransferResponse.class);

        assertThat(response.getStatusCode()).isEqualTo(HttpStatus.OK);
        assertThat(response.getBody().id()).isEqualTo(transferId);
        assertThat(response.getBody().status()).isEqualTo(TransferStatus.PROCESSED);
    }
}
