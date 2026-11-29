package migrations_test

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/domain"
	"github.com/manish-neemnarayan/wallet-transfer-assignment/internal/testutil/testdb"
)

// The transfers_metadata_size CHECK measures octet_length(metadata::text).
// domain.MetadataTextLen must give exactly the same number, or a request
// near the limit passes validation and then fails the CHECK with a 500.
func TestMetadataTextLen_MatchesPostgres(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()

	// Characters Postgres and encoding/json escape differently, plus
	// multi-byte UTF-8.
	alphabet := []string{"a", "Z", "0", " ", "\"", "\\", "/", "\b", "\f", "\n", "\r", "\t",
		"\x01", "\x1f", "\x7f", "<", ">", "&", "é", "€", "🙂", " ", "​"}
	randomString := func(r *rand.Rand, maxLen int) string {
		var b strings.Builder
		for range r.IntN(maxLen + 1) {
			b.WriteString(alphabet[r.IntN(len(alphabet))])
		}
		return b.String()
	}

	r := rand.New(rand.NewPCG(1, 2))
	cases := []map[string]string{
		nil,
		{},
		{"k": ""},
		{"key00": strings.Repeat("v", 500), "key01": "x"},
	}
	for range 300 {
		m := map[string]string{}
		for range r.IntN(6) {
			k := randomString(r, 8)
			if k == "" {
				k = "k"
			}
			m[k] = randomString(r, 40)
		}
		cases = append(cases, m)
	}

	for _, m := range cases {
		in, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if m == nil {
			in = []byte(`{}`) // the service stores absent metadata as {}
		}
		var pgLen int
		if err := db.QueryRow(ctx, `SELECT octet_length($1::jsonb::text)`, string(in)).Scan(&pgLen); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got := domain.MetadataTextLen(m); got != pgLen {
			t.Fatalf("MetadataTextLen(%q) = %d, Postgres says %d", in, got, pgLen)
		}
	}
}
