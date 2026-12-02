//go:build unix

package codex

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeCodex writes an executable `codex` stand-in and points CODEX_BIN at it.
func fakeCodex(t *testing.T, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_BIN", path)
}

const rateLimitsReply = `{"id":2,"result":{"rateLimits":{"limitId":"codex","planType":"plus","primary":{"usedPercent":31,"windowDurationMins":300,"resetsAt":1796179900},"secondary":{"usedPercent":8,"windowDurationMins":10080,"resetsAt":1796528791}}}}`

func TestReadRateLimits_AsksTheAppServerOfTheGivenHome(t *testing.T) {
	// Answers only after all three requests, then waits for end of input as
	// the real app server does. It records its arguments and CODEX_HOME.
	out := filepath.Join(t.TempDir(), "seen")
	fakeCodex(t, `echo "$* $CODEX_HOME" > `+out+`
read a; read b; read c
echo '{"id":1,"result":{}}'
echo '{"method":"remoteControl/status/changed","params":{}}'
echo '`+rateLimitsReply+`'
cat > /dev/null
`)
	got, err := ReadRateLimits("/tmp/some-codex-home", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got.Primary.UsedPercent != 31 || *got.Primary.WindowMinutes != 300 || *got.Primary.ResetsAt != 1796179900 {
		t.Fatalf("primary %+v", got.Primary)
	}
	if got.Secondary.UsedPercent != 8 || *got.Secondary.WindowMinutes != 10080 || *got.PlanType != "plus" {
		t.Fatalf("secondary %+v plan %v", got.Secondary, got.PlanType)
	}
	seen, _ := os.ReadFile(out)
	if strings.TrimSpace(string(seen)) != "app-server /tmp/some-codex-home" {
		t.Fatalf("started as %q", seen)
	}
}

// A launcher whose child never answers and keeps the output open must not
// hold the caller past the deadline.
func TestReadRateLimits_DeadlineHoldsThroughALauncher(t *testing.T) {
	fakeCodex(t, "sleep 30 &\nwait\n")
	start := time.Now()
	if _, err := ReadRateLimits(t.TempDir(), 300*time.Millisecond); err == nil {
		t.Fatal("expected a timeout")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("returned after %v", elapsed)
	}
}

// A launcher that takes the requests, hands the reply to a background child
// and exits leaves that child running; it is stopped once the reply is in.
func TestReadRateLimits_StopsWhatALauncherLeftBehind(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	fakeCodex(t, `read a; read b; read c
sh -c 'echo $$ > `+pidFile+`; echo '"'"'`+rateLimitsReply+`'"'"'; exec sleep 30' &
exit 0
`)
	if _, err := ReadRateLimits(t.TempDir(), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("process %d still running", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAppServerEnv_UsesTheHomesOwnLogin(t *testing.T) {
	got := appServerEnv([]string{"PATH=/bin", "CODEX_HOME=/elsewhere", "CODEX_ACCESS_TOKEN=secret", "HOME=/h"}, "/codex-home")
	want := []string{"PATH=/bin", "HOME=/h", "CODEX_HOME=/codex-home"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("env %v", got)
	}
}

func TestReadRateLimits_ReportsTheAccountItRead(t *testing.T) {
	fakeCodex(t, `read a; read b; read c
echo '{"id":2,"result":{"accountId":"acct-9","rateLimits":{"primary":{"usedPercent":1}}}}'
`)
	got, err := ReadRateLimits(t.TempDir(), 5*time.Second)
	if err != nil || got.AccountID != "acct-9" {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestReadRateLimits_AppServerUnavailable(t *testing.T) {
	t.Setenv("CODEX_BIN", filepath.Join(t.TempDir(), "no-such-codex"))
	if _, err := ReadRateLimits(t.TempDir(), time.Second); err == nil {
		t.Fatal("expected an error without a codex binary")
	}
	// Exits at once, as the real app server does at end of input.
	fakeCodex(t, "exit 1\n")
	if _, err := ReadRateLimits(t.TempDir(), time.Second); err == nil {
		t.Fatal("expected an error when the app server exits without replying")
	}
}

func TestParseRateLimitsReply(t *testing.T) {
	stream := strings.Join([]string{
		`{"id":1,"result":{"codexHome":"/h"}}`,
		`not json`,
		`{"id":2,"result":{"rateLimits":{"planType":"plus","primary":{"usedPercent":31,"windowDurationMins":300,"resetsAt":1796179900},"secondary":null}}}`,
	}, "\n")
	got, err := parseRateLimitsReply(strings.NewReader(stream))
	if err != nil || got.Primary == nil || got.Primary.UsedPercent != 31 || got.Secondary != nil {
		t.Fatalf("got %+v err %v", got, err)
	}
	for name, stream := range map[string]string{
		"error reply":      `{"id":2,"error":{"code":-32600,"message":"not logged in"}}`,
		"closed early":     `{"id":1,"result":{}}`,
		"no rateLimits":    `{"id":2,"result":{}}`,
		"no usable window": `{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":null},"secondary":null}}}`,
	} {
		if _, err := parseRateLimitsReply(strings.NewReader(stream)); err != ErrNoRateLimits {
			t.Errorf("%s: err %v", name, err)
		}
	}
}
