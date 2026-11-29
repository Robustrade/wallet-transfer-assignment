package testdb

import (
	"errors"
	"fmt"
	"testing"
)

// Only a missing Docker daemon may skip the database tests. Any other setup
// failure, such as a broken migration, must fail them; otherwise
// `go test ./...` passes with the whole integration suite skipped.
func TestShouldSkip(t *testing.T) {
	noDocker := fmt.Errorf("%w: cannot connect to the Docker daemon", errDockerUnavailable)
	badMigration := errors.New("migrate template database: syntax error at or near \"CRATE\"")

	tests := []struct {
		name          string
		err           error
		requireDocker bool
		want          bool
	}{
		{"docker missing", noDocker, false, true},
		{"docker missing but required", noDocker, true, false},
		{"migration fails", badMigration, false, false},
		{"container fails to start", errors.New("start postgres container: pull failed"), false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldSkip(tt.err, tt.requireDocker); got != tt.want {
				t.Fatalf("shouldSkip = %v, want %v", got, tt.want)
			}
		})
	}
}
