package domain

import (
	"errors"
	"math"
	"testing"
)

func TestNewAmount(t *testing.T) {
	tests := []struct {
		name    string
		in      int64
		wantErr error
	}{
		{"smallest valid amount", 1, nil},
		{"typical amount", 100, nil},
		{"largest int64", math.MaxInt64, nil},
		{"zero is rejected", 0, ErrInvalidAmount},
		{"negative is rejected", -1, ErrInvalidAmount},
		{"most negative is rejected", math.MinInt64, ErrInvalidAmount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewAmount(tt.in)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("NewAmount(%d) error = %v, want %v", tt.in, err, tt.wantErr)
			}
			if err == nil && got.Int64() != tt.in {
				t.Fatalf("NewAmount(%d) = %d", tt.in, got)
			}
		})
	}
}

func TestAddToBalance(t *testing.T) {
	tests := []struct {
		name    string
		balance int64
		amount  Amount
		want    int64
		wantErr error
	}{
		{"adds to zero", 0, 100, 100, nil},
		{"adds to negative system balance", -500, 100, -400, nil},
		{"reaches max exactly", math.MaxInt64 - 1, 1, math.MaxInt64, nil},
		{"overflows past max", math.MaxInt64, 1, 0, ErrOverflow},
		{"overflows with large amount", 1, math.MaxInt64, 0, ErrOverflow},
		{"from most negative to max-ish is fine", math.MinInt64, math.MaxInt64, -1, nil},
		{"zero amount rejected", 10, 0, 0, ErrInvalidAmount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := addToBalance(tt.balance, tt.amount)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestSubtractFromBalance(t *testing.T) {
	tests := []struct {
		name    string
		balance int64
		amount  Amount
		want    int64
		wantErr error
	}{
		{"subtracts to zero", 100, 100, 0, nil},
		{"may go negative (caller decides if allowed)", 0, 100, -100, nil},
		{"reaches min exactly", math.MinInt64 + 1, 1, math.MinInt64, nil},
		{"overflows past min", math.MinInt64, 1, 0, ErrOverflow},
		{"overflows with large amount", -2, math.MaxInt64, 0, ErrOverflow},
		{"from max to zero-ish is fine", math.MaxInt64, math.MaxInt64, 0, nil},
		{"negative amount rejected", 10, -1, 0, ErrInvalidAmount},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := subtractFromBalance(tt.balance, tt.amount)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}
