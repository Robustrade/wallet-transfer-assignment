// Package wait bounds the waits in tests that coordinate goroutines with
// channels. An unbounded receive hangs until go test's own timeout when
// something goes wrong; wait.For fails the test with a message instead.
package wait

import (
	"testing"
	"time"
)

// Timeout is how long For waits before failing the test.
const Timeout = 10 * time.Second

// For returns the next value from ch, or fails the test after Timeout,
// naming what it was waiting for.
func For[T any](t testing.TB, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(Timeout):
		t.Fatalf("timed out after %v waiting for %s", Timeout, what)
		panic("unreachable")
	}
}
