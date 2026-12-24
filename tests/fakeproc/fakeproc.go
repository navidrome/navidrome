// Package fakeproc lets a test binary stand in for an external program, so
// specs can start a child process without shell or batch scripts.
package fakeproc

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

const envVar = "NAVIDROME_TEST_FAKE_PROCESS"

// Behavior is what the fake process does: it prints its arguments if EchoArgs is set,
// writes Stdout and Stderr, sleeps, and exits with ExitCode.
type Behavior struct {
	EchoArgs       bool
	Stdout, Stderr string
	Sleep          time.Duration
	ExitCode       int
}

// T is the part of testing.TB and GinkgoT() that Install needs.
type T interface {
	Helper()
	Setenv(key, value string)
	Fatalf(format string, args ...any)
}

// Main must be called from the package's TestMain. In a process started by Install
// it acts out the Behavior and exits; otherwise it runs the tests.
func Main(m *testing.M) {
	if spec, ok := os.LookupEnv(envVar); ok {
		var b Behavior
		if err := json.Unmarshal([]byte(spec), &b); err != nil {
			fmt.Fprintln(os.Stderr, "invalid", envVar, err)
			os.Exit(2)
		}
		b.run()
	}
	os.Exit(m.Run())
}

func (b Behavior) run() {
	if b.EchoArgs {
		for _, arg := range os.Args {
			fmt.Println(arg)
		}
	}
	fmt.Fprint(os.Stderr, b.Stderr)
	fmt.Print(b.Stdout)
	time.Sleep(b.Sleep)
	os.Exit(b.ExitCode)
}

// Install makes processes started by the current test act out b, and returns the
// path of the binary to start. The test binary's TestMain must call Main.
func Install(t T, b Behavior) string {
	t.Helper()
	spec, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("encoding fake process behavior: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("finding the test binary: %v", err)
	}
	t.Setenv(envVar, string(spec))
	// Under -race, a fake that exits 0 would otherwise sleep a second first.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	return exe
}
