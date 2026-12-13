package com.wallet.transfer.repository;

import com.wallet.transfer.domain.LedgerEntry;
import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Query;
import org.springframework.stereotype.Repository;

import java.util.List;
import java.util.UUID;

@Repository
public interface LedgerEntryRepository extends JpaRepository<LedgerEntry, UUID> {

    List<LedgerEntry> findByTransferId(UUID transferId);

    List<LedgerEntry> findByWalletId(String walletId);

    /**
     * Verifies ledger integrity: sum of all credits minus sum of all debits must equal zero.
     * A non-zero result indicates a bookkeeping error.
     */
    @Query(value = "SELECT COALESCE(SUM(CASE WHEN type = 'CREDIT' THEN amount ELSE 0 END), 0) - " +
            "COALESCE(SUM(CASE WHEN type = 'DEBIT' THEN amount ELSE 0 END), 0) " +
            "FROM ledger_entries", nativeQuery = true)
    Long calculateLedgerBalance();
}
