package com.wallet.transfer.domain;

import jakarta.persistence.*;
import lombok.Getter;
import lombok.NoArgsConstructor;
import lombok.Setter;

import java.time.Instant;

@Entity
@Table(name = "wallets")
@Getter
@Setter
@NoArgsConstructor
public class Wallet {

    @Id
    private String id;

    @Column(nullable = false)
    private long balance;

    @Column(name = "created_at", nullable = false, updatable = false)
    private Instant createdAt;

    @Column(name = "updated_at", nullable = false)
    private Instant updatedAt;

    public Wallet(String id, long balance) {
        this.id = id;
        this.balance = balance;
    }

    @PrePersist
    void onCreate() {
        createdAt = Instant.now().truncatedTo(java.time.temporal.ChronoUnit.MICROS);
        updatedAt = createdAt;
    }

    @PreUpdate
    void onUpdate() {
        updatedAt = Instant.now().truncatedTo(java.time.temporal.ChronoUnit.MICROS);
    }

    public boolean hasSufficientFunds(long amount) {
        return this.balance >= amount;
    }

    public void debit(long amount) {
        if (!hasSufficientFunds(amount)) {
            throw new IllegalStateException("Insufficient funds");
        }
        this.balance -= amount;
    }

    public boolean canAccept(long amount) {
        return Long.MAX_VALUE - this.balance >= amount;
    }

    public void credit(long amount) {
        if (!canAccept(amount)) {
            throw new IllegalStateException("Credit would overflow destination balance");
        }
        this.balance += amount;
    }
}
