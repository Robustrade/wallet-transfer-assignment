package main

import (
	"strings"
	"testing"
	"time"
)

const module = "example.com/app"

// A run with one passing package, one failing test with a failing subtest, a
// skipped test, a package whose TestMain failed before any test ran, and a
// package with no test files.
const failingRun = `
{"Action":"run","Package":"example.com/app/internal/a","Test":"TestOK"}
{"Action":"pass","Package":"example.com/app/internal/a","Test":"TestOK","Elapsed":0.01}
{"Action":"run","Package":"example.com/app/internal/a","Test":"TestBroken"}
{"Action":"run","Package":"example.com/app/internal/a","Test":"TestBroken/case_one"}
{"Action":"output","Package":"example.com/app/internal/a","Test":"TestBroken/case_one","Output":"    a_test.go:12: balance = 900, want 1000\n"}
{"Action":"fail","Package":"example.com/app/internal/a","Test":"TestBroken/case_one","Elapsed":0}
{"Action":"run","Package":"example.com/app/internal/a","Test":"TestBroken/case_two"}
{"Action":"pass","Package":"example.com/app/internal/a","Test":"TestBroken/case_two","Elapsed":0}
{"Action":"fail","Package":"example.com/app/internal/a","Test":"TestBroken","Elapsed":0.02}
{"Action":"skip","Package":"example.com/app/internal/a","Test":"TestLater","Elapsed":0}
{"Action":"fail","Package":"example.com/app/internal/a","Elapsed":0.5}
{"Action":"output","Package":"example.com/app/internal/b","Output":"open test database: connection refused\n"}
{"Action":"fail","Package":"example.com/app/internal/b","Elapsed":0.1}
{"Action":"output","Package":"example.com/app/internal/c","Output":"?   \texample.com/app/internal/c\t[no test files]\n"}
{"Action":"skip","Package":"example.com/app/internal/c","Elapsed":0}
`

const cleanRun = `
{"Action":"pass","Package":"example.com/app/internal/a","Test":"TestOK","Elapsed":0.01}
{"Action":"pass","Package":"example.com/app/internal/a","Elapsed":0.2}
`

var testFiles = []testFile{
	{path: "internal/a/a_test.go", pkg: "internal/a", tests: []string{"TestMain", "TestOK", "TestBroken", "TestLater", "TestNeverRan"}},
}

func parse(t *testing.T, run string) *results {
	t.Helper()
	res, err := parseEvents(strings.NewReader(run), module)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return res
}

func TestParseEvents_CountsTestsAndSubtests(t *testing.T) {
	res := parse(t, failingRun)

	if got, want := res.count(false), (tally{total: 3, pass: 1, fail: 1, skip: 1}); got != want {
		t.Errorf("test functions = %+v, want %+v", got, want)
	}
	if got, want := res.count(true), (tally{total: 2, pass: 1, fail: 1}); got != want {
		t.Errorf("subtests = %+v, want %+v", got, want)
	}
	if got := res.packages["internal/b"].status; got != "fail" {
		t.Errorf("internal/b status = %q, want fail", got)
	}
}

func TestRender_FailingRunShowsEveryError(t *testing.T) {
	env := runEnv{started: time.Now(), finished: time.Now(), commit: "abc1234", branch: "main", dirty: true, exitCode: 1}
	report := render(parse(t, failingRun), env, testFiles)

	for _, want := range []string{
		"❌ FAIL (exit code 1)",
		"**with uncommitted changes**",
		"### ❌ `TestBroken/case_one` (`internal/a`)",
		"balance = 900, want 1000",                   // the failing subtest's output
		"### ❌ `internal/b` failed outside any test", // TestMain could not open the database
		"open test database: connection refused",
		"**Skipped:** `TestLater` (`internal/a`)",
		"| `internal/c` | no test files | – |",
		"- [x] `TestOK` (PASS",
		"- [ ] `TestBroken` (**FAIL**, 0.02s, 2 subtests)",
		"  - [ ] `case_one` (**FAIL**)",
		"  - [x] `case_two`",
		"- [ ] `TestNeverRan` (NOT RUN)",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report does not contain %q", want)
		}
	}
	if strings.Contains(report, "`TestMain`") {
		t.Error("report lists TestMain as a test")
	}
	if strings.Contains(report, "**None.**") {
		t.Error("a failing run reports no errors")
	}
}

func TestRender_CleanRunReportsNoErrors(t *testing.T) {
	env := runEnv{started: time.Now(), finished: time.Now(), commit: "abc1234", branch: "main"}
	report := render(parse(t, cleanRun), env, testFiles[:1])

	for _, want := range []string{"✅ PASS (exit code 0)", "**None.**", "- **0 failures.**"} {
		if !strings.Contains(report, want) {
			t.Errorf("report does not contain %q", want)
		}
	}
	if strings.Contains(report, "uncommitted") {
		t.Error("report flags uncommitted changes for a clean tree")
	}
}

// A table cell must stay on one line, or the Markdown table breaks.
func TestRender_MultiLineEnvironmentStaysInItsCell(t *testing.T) {
	env := runEnv{started: time.Now(), finished: time.Now(), postgres: "**unreachable** (dial error:\n\t[::1]:5999 refused\n\t127.0.0.1:5999 refused)"}
	report := render(parse(t, cleanRun), env, nil)

	want := "| **PostgreSQL** | **unreachable** (dial error: [::1]:5999 refused 127.0.0.1:5999 refused) |\n"
	if !strings.Contains(report, want) {
		t.Errorf("report does not contain the PostgreSQL row on one line:\n%s", report)
	}
}

func TestRender_NonZeroExitIsNeverAPass(t *testing.T) {
	// go test can fail without any test failing, e.g. when vet stops a package.
	env := runEnv{started: time.Now(), finished: time.Now(), exitCode: 1, stderr: "vet: something went wrong\n"}
	report := render(parse(t, cleanRun), env, nil)

	if !strings.Contains(report, "❌ FAIL (exit code 1)") || !strings.Contains(report, "vet: something went wrong") {
		t.Errorf("report for a failed go test run does not say so:\n%s", report)
	}
}
