// Command test-report runs the whole test suite and writes TEST_REPORT.md: when
// and where it ran, every test and subtest with its result, and the errors that
// run found. Run it from the repository root with `make test-report`.
//
// The report is written even when tests fail, with each failure's output. The
// command then exits with status 1, so `make` reports the failure too.
package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"wallet-transfer-app/version1/internal/config"

	"github.com/jackc/pgx/v5"
)

const reportFile = "TEST_REPORT.md"

var testArgs = []string{"test", "-race", "-count=1", "-json", "./..."}

func main() {
	code, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "test-report:", err)
		os.Exit(2)
	}
	os.Exit(code)
}

func run() (int, error) {
	modulePath, err := readModulePath("go.mod")
	if err != nil {
		return 0, fmt.Errorf("%w (run it from the repository root: make test-report)", err)
	}

	env := runEnv{
		goVersion: runtime.Version(),
		postgres:  postgresVersion(),
		platform:  platform(),
		command:   "go " + strings.Join(withoutJSON(testArgs), " "),
	}
	env.commit = gitOrUnknown("rev-parse", "--short", "HEAD")
	env.branch = gitOrUnknown("branch", "--show-current")
	status, err := git("status", "--porcelain", "--", ".", ":(exclude)"+reportFile)
	env.dirty = err == nil && status != ""

	fmt.Println("running", env.command)
	cmd := exec.Command("go", testArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	env.started = time.Now()
	runErr := cmd.Run()
	env.finished = time.Now()
	env.stderr = stderr.String()
	var exitErr *exec.ExitError
	switch {
	case errors.As(runErr, &exitErr):
		env.exitCode = exitErr.ExitCode()
	case runErr != nil:
		return 0, fmt.Errorf("run go test: %w", runErr)
	}

	res, err := parseEvents(&stdout, modulePath)
	if err != nil {
		return 0, err
	}
	files, err := findTestFiles(".")
	if err != nil {
		return 0, fmt.Errorf("find test files: %w", err)
	}
	if err := os.WriteFile(reportFile, []byte(render(res, env, files)), 0o644); err != nil {
		return 0, err
	}

	top, sub := res.count(false), res.count(true)
	fmt.Printf("wrote %s: %d passed, %d failed, %d skipped (%d test functions, %d subtests), go test exit code %d\n",
		reportFile, top.pass+sub.pass, top.fail+sub.fail, top.skip+sub.skip, top.total, sub.total, env.exitCode)
	if env.exitCode != 0 {
		return 1, nil
	}
	return 0, nil
}

func withoutJSON(args []string) []string {
	var out []string
	for _, a := range args {
		if a != "-json" {
			out = append(out, a)
		}
	}
	return out
}

var moduleRE = regexp.MustCompile(`(?m)^module\s+(\S+)`)

func readModulePath(goMod string) (string, error) {
	src, err := os.ReadFile(goMod)
	if err != nil {
		return "", err
	}
	m := moduleRE.FindSubmatch(src)
	if m == nil {
		return "", fmt.Errorf("%s has no module line", goMod)
	}
	return string(m[1]), nil
}

// postgresVersion reports the server the database tests run against, naming the
// database but never the URL, which may hold a password.
func postgresVersion() string {
	cfg, err := config.Load(".env")
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	connCfg, err := pgx.ParseConfig(cfg.TestDatabaseURL)
	if err != nil {
		return "unknown (TEST_DATABASE_URL: " + err.Error() + ")"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, connCfg)
	if err != nil {
		return fmt.Sprintf("**unreachable** (database `%s`: %v)", connCfg.Database, err)
	}
	defer conn.Close(ctx)
	var version string
	if err := conn.QueryRow(ctx, "SHOW server_version").Scan(&version); err != nil {
		return "unknown (" + err.Error() + ")"
	}
	return fmt.Sprintf("%s (`%s`; each test package builds its own schema from `db/migrations`)", version, connCfg.Database)
}

func platform() string {
	switch runtime.GOOS {
	case "darwin":
		if out, err := exec.Command("sw_vers", "-productVersion").Output(); err == nil {
			return "macOS " + strings.TrimSpace(string(out)) + ", " + runtime.GOARCH
		}
	case "linux":
		if f, err := os.Open("/etc/os-release"); err == nil {
			defer f.Close()
			for s := bufio.NewScanner(f); s.Scan(); {
				if name, ok := strings.CutPrefix(s.Text(), "PRETTY_NAME="); ok {
					return strings.Trim(name, `"`) + ", " + runtime.GOARCH
				}
			}
		}
	}
	return runtime.GOOS + ", " + runtime.GOARCH
}

// git runs git and returns its trimmed output.
func git(args ...string) (string, error) {
	out, err := exec.Command("git", args...).Output()
	return strings.TrimSpace(string(out)), err
}

func gitOrUnknown(args ...string) string {
	out, err := git(args...)
	if err != nil || out == "" {
		return "unknown"
	}
	return out
}
