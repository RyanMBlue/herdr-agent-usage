/**
 * Asks the Codex app server for the signed-in account's rate limits.
 *
 * Codex records its windows in a rollout only for threads it persists, so
 * work driven through the app server on ephemeral threads spends quota
 * without leaving a reading behind. The app server answers
 * account/rateLimits/read without a thread or a turn, so asking spends no
 * quota. This file owns that exchange and its wire format; callers get plain
 * windows.
 */
package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"
)

// RateLimitWindow is one window as the app server reports it.
type RateLimitWindow struct {
	UsedPercent   float64
	WindowMinutes *int
	ResetsAt      *int64 // unix seconds
}

// RateLimits is the account's primary (short) and secondary (weekly) window
// and its raw plan type, the same windows a rollout records.
type RateLimits struct {
	Primary   *RateLimitWindow
	Secondary *RateLimitWindow
	PlanType  *string
	// AccountID is the account the app server read, when it says. It can
	// differ from auth.json's (an inherited CODEX_ACCESS_TOKEN wins there).
	AccountID string
}

// ErrNoRateLimits means the app server gave no usable reading: it refused
// the request, closed early, or reported no window with a percentage.
var ErrNoRateLimits = errors.New("codex app-server: no rate-limit reading")

// The process is stopped this long after the deadline even if a child of a
// launcher script still holds its output open.
const appServerWaitDelay = time.Second

// ReadRateLimits starts `codex app-server` for home, sends initialize and
// account/rateLimits/read, and stops it on the reply or at timeout. Nothing
// else is requested. The app server exits at end of input before answering,
// so input stays open until the reply arrives.
func ReadRateLimits(home string, timeout time.Duration) (*RateLimits, error) {
	binary, err := exec.LookPath(binaryName())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "app-server")
	cmd.Env = appServerEnv(os.Environ(), home)
	// `codex` is often a launcher that starts the native app server as a
	// child; stopping only the launcher would leave that child running and
	// holding the output open, so the whole process group is stopped.
	stopProcessGroupOnCancel(cmd)
	cmd.WaitDelay = appServerWaitDelay
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// On return, input is closed first so the app server exits by itself;
	// Wait then reaps it, and the still-running deadline stops it if not.
	// Last, anything a launcher left behind in the group is stopped too.
	defer stopProcessGroup(cmd)
	defer func() { _ = cmd.Wait() }()
	defer func() { _ = stdin.Close() }()

	requests := []string{
		`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"usagebar","title":null,"version":"1"}}}`,
		`{"method":"initialized"}`,
		`{"id":2,"method":"account/rateLimits/read"}`,
	}
	for _, line := range requests {
		if _, err := io.WriteString(stdin, line+"\n"); err != nil {
			return nil, err
		}
	}

	// Read on the side so the deadline holds even if the output never closes.
	type reply struct {
		limits *RateLimits
		err    error
	}
	done := make(chan reply, 1)
	go func() {
		limits, err := parseRateLimitsReply(stdout)
		done <- reply{limits, err}
	}()
	select {
	case r := <-done:
		return r.limits, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// parseRateLimitsReply reads app-server lines until the reply to request 2,
// skipping notifications and the initialize reply.
func parseRateLimitsReply(r io.Reader) (*RateLimits, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		var msg struct {
			ID     *int            `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &msg) != nil || msg.ID == nil || *msg.ID != 2 {
			continue
		}
		if len(msg.Error) > 0 && string(msg.Error) != "null" {
			return nil, ErrNoRateLimits
		}
		return rateLimitsFromResult(msg.Result)
	}
	return nil, ErrNoRateLimits
}

type wireWindow struct {
	UsedPercent        *float64 `json:"usedPercent"`
	WindowDurationMins *float64 `json:"windowDurationMins"`
	ResetsAt           *float64 `json:"resetsAt"`
}

// rateLimitsFromResult decodes the reply's backward-compatible single-bucket
// view, "rateLimits", which mirrors what a rollout records.
func rateLimitsFromResult(raw json.RawMessage) (*RateLimits, error) {
	var result struct {
		AccountID  *string `json:"accountId"`
		RateLimits *struct {
			Primary   *wireWindow `json:"primary"`
			Secondary *wireWindow `json:"secondary"`
			PlanType  *string     `json:"planType"`
		} `json:"rateLimits"`
	}
	if json.Unmarshal(raw, &result) != nil || result.RateLimits == nil {
		return nil, ErrNoRateLimits
	}
	out := &RateLimits{
		Primary:   result.RateLimits.Primary.window(),
		Secondary: result.RateLimits.Secondary.window(),
		PlanType:  result.RateLimits.PlanType,
	}
	if result.AccountID != nil {
		out.AccountID = *result.AccountID
	}
	if out.Primary == nil && out.Secondary == nil {
		return nil, ErrNoRateLimits
	}
	return out, nil
}

func (w *wireWindow) window() *RateLimitWindow {
	if w == nil || !finite(w.UsedPercent) {
		return nil
	}
	out := &RateLimitWindow{UsedPercent: *w.UsedPercent}
	if finite(w.WindowDurationMins) {
		m := int(*w.WindowDurationMins)
		out.WindowMinutes = &m
	}
	if finite(w.ResetsAt) {
		r := int64(*w.ResetsAt)
		out.ResetsAt = &r
	}
	return out
}

func finite(v *float64) bool {
	return v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0)
}

// appServerEnv is the caller's environment with CODEX_HOME set to home and
// any credential override removed, so the app server reads the login stored
// in that home: the one the reading is filed under. (An inherited
// CODEX_ACCESS_TOKEN would otherwise win and may name another account.)
func appServerEnv(environ []string, home string) []string {
	out := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		if strings.HasPrefix(kv, "CODEX_HOME=") || strings.HasPrefix(kv, "CODEX_ACCESS_TOKEN=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "CODEX_HOME="+home)
}

func binaryName() string {
	if v := os.Getenv("CODEX_BIN"); v != "" {
		return v
	}
	return "codex"
}
