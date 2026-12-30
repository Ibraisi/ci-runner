package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"time"
)

// Step is one unit of work. Run is a plain Go function, so a step can be
// a shell command, an HTTP call, a loop, or anything else.
type Step struct {
	Name string
	Run  func(ctx context.Context) error
}

// steps is the pipeline. This is the part you edit.
var steps = []Step{
	{"info", info},
	{"vet", command("go", "vet", "./...")},
	{"test", command("go", "test", "-v", "./...")},
	{"build", command("go", "build", "-o", "bin/app", ".")},
	{"smoke", smoke},
}

// info is a step written in pure Go.
func info(ctx context.Context) error {
	fmt.Printf("go:     %s\n", runtime.Version())
	fmt.Printf("os:     %s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Printf("commit: %s\n", envOr("GITHUB_SHA", "local"))
	return nil
}

// smoke runs the built binary and checks what it prints.
func smoke(ctx context.Context) error {
	out, err := exec.CommandContext(ctx, "./bin/app", "Ibrahim").CombinedOutput()
	if err != nil {
		return fmt.Errorf("run app: %w: %s", err, out)
	}
	got, want := strings.TrimSpace(string(out)), "Hello, Ibrahim!"
	if got != want {
		return fmt.Errorf("got %q, want %q", got, want)
	}
	fmt.Println("output ok:", got)
	return nil
}

func main() {
	// Ctrl+C, or a cancelled job, stops the running command too.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	selected, err := pick(steps, os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	ok := runAll(ctx, selected)
	if !ok {
		os.Exit(1) // a non-zero exit code is what turns the job red
	}
}

// runAll runs steps in order, stops at the first failure, and always
// writes the report.
func runAll(ctx context.Context, steps []Step) bool {
	var report strings.Builder
	report.WriteString("| Step | Result | Time |\n|---|---|---|\n")

	ok := true
	for _, s := range steps {
		if !ok {
			fmt.Fprintf(&report, "| %s | skipped | - |\n", s.Name)
			continue
		}

		groupStart(s.Name)
		start := time.Now()
		err := s.Run(ctx)
		took := time.Since(start).Round(time.Millisecond)
		groupEnd()

		result := "pass"
		if err != nil {
			ok = false
			result = "FAIL"
			reportError(s.Name, err)
		}
		fmt.Fprintf(&report, "| %s | %s | %s |\n", s.Name, result, took)
	}

	writeSummary(report.String())
	return ok
}

// command turns a command line into a step function.
func command(name string, args ...string) func(context.Context) error {
	return func(ctx context.Context) error {
		fmt.Println("$", name, strings.Join(args, " "))
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stdout // one stream keeps the lines in order
		return cmd.Run()
	}
}

// pick returns the steps named in args, or all of them if args is empty.
func pick(all []Step, names []string) ([]Step, error) {
	if len(names) == 0 {
		return all, nil
	}
	var out []Step
	for _, n := range names {
		found := false
		for _, s := range all {
			if s.Name == n {
				out = append(out, s)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown step %q", n)
		}
	}
	return out, nil
}

// --- Output: GitHub format in Actions, plain text everywhere else ---

var onGitHub = os.Getenv("GITHUB_ACTIONS") == "true"

func groupStart(name string) {
	if onGitHub {
		fmt.Printf("::group::%s\n", name)
		return
	}
	fmt.Printf("\n==> %s\n", name)
}

func groupEnd() {
	if onGitHub {
		fmt.Println("::endgroup::")
	}
}

func reportError(step string, err error) {
	if onGitHub {
		// A workflow command must fit on one line, so escape newlines.
		msg := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(err.Error())
		fmt.Printf("::error title=%s failed::%s\n", step, msg)
		return
	}
	fmt.Printf("ERROR %s: %v\n", step, err)
}

func writeSummary(markdown string) {
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		fmt.Printf("\n%s", markdown)
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Println("could not write summary:", err)
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "## Pipeline\n\n%s", markdown)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
