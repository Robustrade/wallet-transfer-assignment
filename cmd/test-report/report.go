package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// event is one line of `go test -json` output (see `go doc test2json`).
type event struct {
	Action     string
	Package    string
	ImportPath string // set on build-output and build-fail events
	Test       string
	Elapsed    float64
	Output     string
}

// outcome is what one test, or one package outside its tests, reported.
type outcome struct {
	status  string // pass, fail or skip; empty if it never finished
	elapsed float64
	output  []string
}

// results is everything one `go test -json` run reported. Package paths are
// relative to the module ("internal/config").
type results struct {
	tests    map[string]map[string]*outcome // package → test name (subtests as Parent/sub) → outcome
	packages map[string]*outcome            // package → outcome; output is what it printed outside any test
	builds   map[string][]string            // package → build errors
}

func parseEvents(r io.Reader, modulePath string) (*results, error) {
	res := &results{
		tests:    map[string]map[string]*outcome{},
		packages: map[string]*outcome{},
		builds:   map[string][]string{},
	}
	rel := func(p string) string {
		return strings.TrimPrefix(strings.TrimPrefix(p, modulePath), "/")
	}

	dec := json.NewDecoder(r)
	for {
		var e event
		if err := dec.Decode(&e); errors.Is(err, io.EOF) {
			return res, nil
		} else if err != nil {
			return nil, fmt.Errorf("read go test output: %w", err)
		}

		switch e.Action {
		case "build-output": // ImportPath is "pkg" or "pkg [pkg.test]"
			if fields := strings.Fields(e.ImportPath); len(fields) > 0 {
				pkg := rel(fields[0])
				res.builds[pkg] = append(res.builds[pkg], e.Output)
			}
			continue
		case "build-fail":
			continue
		}

		pkg := rel(e.Package)
		var o *outcome
		if e.Test == "" {
			if res.packages[pkg] == nil {
				res.packages[pkg] = &outcome{}
			}
			o = res.packages[pkg]
		} else {
			if res.tests[pkg] == nil {
				res.tests[pkg] = map[string]*outcome{}
			}
			if res.tests[pkg][e.Test] == nil {
				res.tests[pkg][e.Test] = &outcome{}
			}
			o = res.tests[pkg][e.Test]
		}

		switch e.Action {
		case "output":
			o.output = append(o.output, e.Output)
		case "pass", "fail", "skip":
			o.status, o.elapsed = e.Action, e.Elapsed
		}
	}
}

type tally struct{ total, pass, fail, skip int }

// count tallies top-level tests, or subtests when sub is true.
func (r *results) count(sub bool) tally {
	var t tally
	for _, tests := range r.tests {
		for name, o := range tests {
			if strings.Contains(name, "/") != sub {
				continue
			}
			t.total++
			switch o.status {
			case "pass":
				t.pass++
			case "fail":
				t.fail++
			case "skip":
				t.skip++
			}
		}
	}
	return t
}

type testRef struct{ pkg, name string }

// withStatus lists every test and subtest with the given status, sorted.
func (r *results) withStatus(status string) []testRef {
	var refs []testRef
	for pkg, tests := range r.tests {
		for name, o := range tests {
			if o.status == status {
				refs = append(refs, testRef{pkg, name})
			}
		}
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].pkg != refs[j].pkg {
			return refs[i].pkg < refs[j].pkg
		}
		return refs[i].name < refs[j].name
	})
	return refs
}

// allOutput is every line any test or package printed.
func (r *results) allOutput() string {
	var b strings.Builder
	for _, o := range r.packages {
		b.WriteString(strings.Join(o.output, ""))
	}
	for _, tests := range r.tests {
		for _, o := range tests {
			b.WriteString(strings.Join(o.output, ""))
		}
	}
	return b.String()
}

// testFile is a _test.go file and its test functions, in source order.
type testFile struct {
	path  string // relative to the repository root
	pkg   string // relative to the module, as in results
	tests []string
}

var testFuncRE = regexp.MustCompile(`(?m)^func (Test\w+)\(t \*testing\.T\)`)

func findTestFiles(root string) ([]testFile, error) {
	var files []testFile
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != root && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var tests []string
		for _, m := range testFuncRE.FindAllStringSubmatch(string(src), -1) {
			tests = append(tests, m[1])
		}
		if len(tests) == 0 {
			return nil
		}
		relPath, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(filepath.Dir(relPath))
		if pkg == "." {
			pkg = ""
		}
		files = append(files, testFile{path: filepath.ToSlash(relPath), pkg: pkg, tests: tests})
		return nil
	})
	return files, err
}

// sections orders the checklist and names its sections; other packages follow,
// under their path.
var sections = []struct{ pkg, title string }{
	{"internal/wallet/transaction", "Service: transfers, ledger, idempotency, states, concurrency, timeouts (real Postgres)"},
	{"internal/router", "HTTP API"},
	{"internal/wallet-persistance-db", "Repository"},
	{"internal/database", "Connection pool"},
	{"internal/config", "Settings"},
}

func sectionRank(pkg string) (int, string) {
	for i, s := range sections {
		if s.pkg == pkg {
			return i, s.title
		}
	}
	return len(sections), pkg
}

// runEnv describes the run the report is about.
type runEnv struct {
	started, finished time.Time
	commit, branch    string
	dirty             bool // uncommitted changes besides the report itself
	goVersion         string
	postgres          string
	platform          string
	command           string
	exitCode          int
	stderr            string
}

const timeFormat = "2006-01-02 15:04:05 MST (UTC-0700)"

func render(r *results, env runEnv, files []testFile) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	top, sub := r.count(false), r.count(true)
	failed, skipped := r.withStatus("fail"), r.withStatus("skip")
	output := r.allOutput()
	races := strings.Count(output, "WARNING: DATA RACE")
	panics := len(regexp.MustCompile(`(?m)^panic:`).FindAllString(output, -1))
	clean := env.exitCode == 0 && len(failed) == 0 && len(skipped) == 0 && races == 0 && panics == 0 && len(r.builds) == 0

	w("# Test Report: Wallet Transfer Service\n")
	w("Generated by `make test-report` from the latest full run of the test suite. It lists every test with its result, and the errors that run found.\n")

	w("## Latest run\n")
	w("| | |\n|---|---|")
	w("| **Run started** | %s |", env.started.Format(timeFormat))
	w("| **Run finished** | %s |", env.finished.Format(timeFormat))
	commit := fmt.Sprintf("`%s` on `%s`", env.commit, env.branch)
	if env.dirty {
		commit += ", **with uncommitted changes**"
	}
	w("| **Commit** | %s |", commit)
	w("| **Command** | `%s` |", env.command)
	w("| **Go** | %s |", cell(env.goVersion))
	w("| **PostgreSQL** | %s |", cell(env.postgres))
	w("| **Platform** | %s |", cell(env.platform))
	result := "✅ PASS"
	if !clean {
		result = "❌ FAIL"
	}
	w("| **Result** | %s (exit code %d) |\n", result, env.exitCode)

	w("### Summary\n")
	w("| | Total | Passed | Failed | Skipped |\n|---|---|---|---|---|")
	w("| Test functions | %d | %d | %d | %d |", top.total, top.pass, top.fail, top.skip)
	w("| Subtests | %d | %d | %d | %d |", sub.total, sub.pass, sub.fail, sub.skip)
	w("| **All** | **%d** | **%d** | **%d** | **%d** |\n", top.total+sub.total, top.pass+sub.pass, top.fail+sub.fail, top.skip+sub.skip)

	w("| Package | Result | Time |\n|---|---|---|")
	pkgs := make([]string, 0, len(r.packages))
	for pkg := range r.packages {
		pkgs = append(pkgs, pkg)
	}
	sort.Strings(pkgs)
	for _, pkg := range pkgs {
		o := r.packages[pkg]
		switch {
		case strings.Contains(strings.Join(o.output, ""), "[no test files]"):
			w("| `%s` | no test files | – |", pkg)
		case o.status == "":
			w("| `%s` | **did not finish** | – |", pkg)
		default:
			w("| `%s` | %s | %.2fs |", pkg, label(o.status), o.elapsed)
		}
	}
	w("")

	w("## Errors found\n")
	if clean {
		w("**None.** The latest run found:\n")
		w("- **0 failures.** Every test function and subtest passed.")
		w("- **0 data races.** The race detector (`-race`) reported nothing.")
		w("- **0 panics.**")
		w("- **0 skipped tests.** Every database test ran against Postgres.\n")
	} else {
		writeErrors(w, r, env, failed, skipped, races, panics)
	}
	w("Bugs that earlier runs found, all fixed, are recorded in [documentation.md](documentation.md) (sections 7.4 and 8).\n")

	w("## Checklist\n")
	w("`[x]` means the test passed in the latest run. Subtests are listed under their test, with the names Go gives them (spaces become `_`).\n")
	sort.SliceStable(files, func(i, j int) bool {
		ri, _ := sectionRank(files[i].pkg)
		rj, _ := sectionRank(files[j].pkg)
		if ri != rj {
			return ri < rj
		}
		return files[i].path < files[j].path
	})
	lastPkg := "\x00"
	for _, f := range files {
		if f.pkg != lastPkg {
			_, title := sectionRank(f.pkg)
			w("### %s (`%s`)\n", title, f.pkg)
			lastPkg = f.pkg
		}
		w("#### [%s](%s)\n", filepath.Base(f.path), f.path)
		for _, name := range f.tests {
			if name == "TestMain" {
				continue
			}
			o := r.tests[f.pkg][name]
			if o == nil || o.status == "" {
				w("- [ ] `%s` (NOT RUN)", name)
				continue
			}
			var children []string
			for t := range r.tests[f.pkg] {
				if strings.HasPrefix(t, name+"/") {
					children = append(children, t)
				}
			}
			sort.Strings(children)
			extra := ""
			if len(children) > 0 {
				extra = fmt.Sprintf(", %d subtests", len(children))
			}
			w("- [%s] `%s` (%s, %.2fs%s)", mark(o.status), name, label(o.status), o.elapsed, extra)
			for _, c := range children {
				co := r.tests[f.pkg][c]
				suffix := ""
				if co.status != "pass" {
					suffix = " (" + label(co.status) + ")"
				}
				w("  - [%s] `%s`%s", mark(co.status), strings.TrimPrefix(c, name+"/"), suffix)
			}
		}
		w("")
	}

	w("## How to reproduce\n")
	w("```bash\nmake test-report                 # runs the suite and rewrites this file\nmake test                        # the same tests, without the report\n```\n")
	w("The database tests need a reachable Postgres at `TEST_DATABASE_URL` (default `postgres://localhost:5432/wallet_test?sslmode=disable`). If none is reachable, the test packages fail rather than skip.")
	return b.String()
}

func writeErrors(w func(string, ...any), r *results, env runEnv, failed, skipped []testRef, races, panics int) {
	block := func(lines []string) {
		w("```\n%s\n```\n", strings.TrimSpace(strings.Join(lines, "")))
	}

	pkgs := make([]string, 0, len(r.builds))
	for pkg := range r.builds {
		pkgs = append(pkgs, pkg)
	}
	sort.Strings(pkgs)
	for _, pkg := range pkgs {
		w("### ❌ `%s` did not build\n", pkg)
		block(r.builds[pkg])
	}

	// A package can fail outside any test, e.g. when TestMain cannot open the database.
	failedTests := map[string]bool{}
	for _, f := range failed {
		failedTests[f.pkg] = true
	}
	pkgs = pkgs[:0]
	for pkg, o := range r.packages {
		if o.status == "fail" && !failedTests[pkg] && r.builds[pkg] == nil {
			pkgs = append(pkgs, pkg)
		}
	}
	sort.Strings(pkgs)
	for _, pkg := range pkgs {
		w("### ❌ `%s` failed outside any test\n", pkg)
		block(r.packages[pkg].output)
	}

	for _, f := range failed {
		w("### ❌ `%s` (`%s`)\n", f.name, f.pkg)
		block(r.tests[f.pkg][f.name].output)
	}

	if len(skipped) > 0 {
		names := make([]string, len(skipped))
		for i, s := range skipped {
			names[i] = fmt.Sprintf("`%s` (`%s`)", s.name, s.pkg)
		}
		w("**Skipped:** %s\n", strings.Join(names, ", "))
	}
	w("- Data races reported: %d", races)
	w("- Panics: %d\n", panics)
	if strings.TrimSpace(env.stderr) != "" {
		w("Other output from `go test`:\n")
		block([]string{env.stderr})
	}
}

// cell puts s on one line, as a Markdown table cell must be.
func cell(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func mark(status string) string {
	if status == "pass" {
		return "x"
	}
	return " "
}

func label(status string) string {
	switch status {
	case "pass":
		return "PASS"
	case "fail":
		return "**FAIL**"
	case "skip":
		return "SKIP"
	}
	return "NOT RUN"
}
