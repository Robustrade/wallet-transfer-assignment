package domain

import (
	"math"
	"strings"
	"testing"
)

func TestRequestValidation(t *testing.T) {
	valid := Request{Key: "key", From: "a", To: "b", Amount: 1}
	cases := []struct {
		name   string
		change func(*Request)
	}{
		{"missing key", func(r *Request) { r.Key = "" }}, {"blank source", func(r *Request) { r.From = " " }},
		{"blank destination", func(r *Request) { r.To = "" }}, {"self transfer", func(r *Request) { r.To = r.From }},
		{"zero", func(r *Request) { r.Amount = 0 }}, {"negative", func(r *Request) { r.Amount = -1 }},
		{"long key", func(r *Request) { r.Key = strings.Repeat("x", 129) }},
		{"surrounding whitespace", func(r *Request) { r.To = " b" }},
	}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := valid
			tc.change(&r)
			if r.Validate() == nil {
				t.Fatal("accepted invalid request")
			}
		})
	}
}

func TestDecision(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		source, destination, amount int64
		code                        string
	}{
		{"success", 100, 0, 100, ""}, {"insufficient", 99, 0, 100, "insufficient_funds"},
		{"overflow", 100, math.MaxInt64, 1, "balance_overflow"},
		{"exact max", 100, math.MaxInt64 - 100, 100, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := CheckBalances(tc.source, tc.destination, tc.amount)
			code := ""
			if e != nil {
				code = e.Code
			}
			if code != tc.code {
				t.Fatalf("got %q want %q", code, tc.code)
			}
		})
	}
}

func TestRejectNULIdentifiers(t *testing.T) {
	for _, r := range []Request{{Key: "k\x00", From: "a", To: "b", Amount: 1}, {Key: "k", From: "a\x00", To: "b", Amount: 1}, {Key: "k", From: "a", To: "b\x00", Amount: 1}} {
		if r.Validate() == nil {
			t.Fatal("accepted NUL, which PostgreSQL text cannot store")
		}
	}
}
