package ai

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// maxOutput caps what a CLI may print: a structured answer is a few KB; a runaway process must
// not grow the app's memory without bound.
const maxOutput = 4 << 20

// cappedBuffer keeps the first maxOutput bytes and drops the rest.
type cappedBuffer struct{ bytes.Buffer }

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := maxOutput - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// result is a finished CLI run.
type result struct {
	stdout, stderr string
	exitCode       int
}

// runCLI runs binary with args in an empty temporary folder — so no project's configuration,
// hooks or MCP servers are loaded — with the augmented PATH. The input goes through stdin, or, when
// inputFile is set, into a 0600 file of that name in the work folder instead (agy 1.5.30 never
// reads stdin, piped or redirected: measured, it answered "no content received" and only found a
// file sitting in its folder). The context's deadline bounds the run; on cancellation the whole
// process tree is killed, not just the direct child (the CLIs spawn node and helpers of their own).
func runCLI(ctx context.Context, binary string, args []string, input, inputFile string, dirs []string) (result, error) {
	work, err := os.MkdirTemp("", "app-finance-ai-")
	if err != nil {
		return result{}, fmt.Errorf("creating the work folder: %w", err)
	}
	defer func() { _ = os.RemoveAll(work) }() // a leftover temp folder is harmless
	stdin := input
	if inputFile != "" {
		if err := os.WriteFile(filepath.Join(work, inputFile), []byte(input), 0o600); err != nil {
			return result{}, fmt.Errorf("writing the input file: %w", err)
		}
		stdin = ""
	}

	// gosec G204: the binary is one of the four known CLIs found by findBinary and the arguments
	// are a slice, never a shell line.
	cmd := exec.CommandContext(ctx, binary, args...) //nolint:gosec
	cmd.Dir = work
	cmd.Env = childEnv(binary, dirs)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr cappedBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	setProcessGroup(cmd)
	cmd.Cancel = func() error { return killTree(cmd) }
	cmd.WaitDelay = 5 * time.Second

	runErr := cmd.Run()
	res := result{stdout: stdout.String(), stderr: stderr.String(), exitCode: cmd.ProcessState.ExitCode()}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return res, ctxErr
	}
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) {
		return res, runErr // could not start, or the I/O failed
	}
	return res, nil
}

// childEnv is this process's environment with PATH replaced, and nothing added: no credential is
// ever handed to a child.
func childEnv(binary string, dirs []string) []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(strings.ToUpper(kv), "PATH=") {
			out = append(out, kv)
		}
	}
	return append(out, "PATH="+childPath(binary, dirs))
}

// lastLine is the last non-empty line of s, for an error detail.
func lastLine(s string) string {
	for _, line := range slices.Backward(strings.Split(strings.TrimSpace(s), "\n")) {
		if line = strings.TrimSpace(line); line != "" {
			if len(line) > 300 {
				line = line[:300] + "…"
			}
			return line
		}
	}
	return ""
}

// classify maps what a CLI said about a failure to a Kind. The CLIs report these in prose that
// changes between versions, so the match is deliberately loose and falls back to KindFailed.
func classify(text string) Kind {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "usage limit"), strings.Contains(t, "limit reached"),
		strings.Contains(t, "rate limit"), strings.Contains(t, "quota"),
		strings.Contains(t, "too many requests"), strings.Contains(t, "resource_exhausted"):
		return KindUsageLimit
	case strings.Contains(t, "/login"), strings.Contains(t, "not logged in"),
		strings.Contains(t, "log in"), strings.Contains(t, "sign in"), strings.Contains(t, "login"),
		strings.Contains(t, "unauthorized"), strings.Contains(t, "authenticat"),
		strings.Contains(t, "oauth"), strings.Contains(t, "credential"):
		return KindSignedOut
	}
	return KindFailed
}

// cliError turns a failed run into an *Error.
func cliError(ctx context.Context, id EngineID, err error, res result, said string) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &Error{Engine: id, Kind: KindTimeout, Err: err}
	}
	if err != nil {
		return &Error{Engine: id, Kind: KindFailed, Err: err}
	}
	detail := said
	if detail == "" {
		detail = lastLine(res.stderr)
	}
	if detail == "" {
		detail = lastLine(res.stdout)
	}
	kind := classify(said + "\n" + res.stderr)
	if kind == KindFailed && res.exitCode == 0 {
		kind = KindNoOutput
	}
	return &Error{Engine: id, Kind: kind, Detail: detail}
}
