package ptyxis

import (
	"errors"
	"slices"
	"testing"
)

// pinShell forces loginShell to a deterministic value for the test and
// restores it afterward.
func pinShell(t *testing.T, sh string) {
	t.Helper()
	old := loginShell
	loginShell = func() string { return sh }
	t.Cleanup(func() { loginShell = old })
}

// TestSpawnTabBasicNoEnv verifies the single ptyxis argv with no env vars:
// ptyxis --tab -d <cwd> -T <title> -- <shell> -i -c " <command>; exec <shell> -i"
func TestSpawnTabBasicNoEnv(t *testing.T) {
	pinShell(t, "/bin/bash")
	var calls [][]string
	old := Runner
	Runner = func(args []string) error {
		calls = append(calls, append([]string(nil), args...))
		return nil
	}
	t.Cleanup(func() { Runner = old })

	if err := SpawnTab("my-task", "/tmp", "echo hi", nil); err != nil {
		t.Fatalf("SpawnTab: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("expected 1 call, got %d: %v", len(calls), calls)
	}
	want := []string{
		"--tab", "-d", "/tmp", "-T", "my-task", "--",
		"/bin/bash", "-i", "-c", " echo hi; exec /bin/bash -i",
	}
	if !slices.Equal(calls[0], want) {
		t.Errorf("argv = %v;\nwant %v", calls[0], want)
	}
}

// TestSpawnTabEnvVarsSorted verifies env vars are emitted alphabetically,
// each value shell-quoted, space-separated, before the command — matching
// the other backends' env-prefix contract.
func TestSpawnTabEnvVarsSorted(t *testing.T) {
	pinShell(t, "/usr/bin/zsh")
	var runLine string
	old := Runner
	Runner = func(args []string) error {
		runLine = args[len(args)-1] // the -c command string is last
		return nil
	}
	t.Cleanup(func() { Runner = old })

	envVars := map[string]string{
		"FLOW_TASK": "my-task",
		"FLOW_ROOT": "/home/me/.flow",
	}
	if err := SpawnTab("flow/my-task", "/home/me/repo", "claude --resume abc", envVars); err != nil {
		t.Fatalf("SpawnTab: %v", err)
	}
	want := " FLOW_ROOT='/home/me/.flow' FLOW_TASK='my-task' claude --resume abc; exec /usr/bin/zsh -i"
	if runLine != want {
		t.Errorf("run line = %q;\nwant %q", runLine, want)
	}
}

// TestSpawnTabQuotesEnvValues verifies a value containing a single quote
// is escaped via POSIX single-quote escaping.
func TestSpawnTabQuotesEnvValues(t *testing.T) {
	pinShell(t, "/bin/bash")
	var runLine string
	old := Runner
	Runner = func(args []string) error {
		runLine = args[len(args)-1]
		return nil
	}
	t.Cleanup(func() { Runner = old })

	if err := SpawnTab("t", "/tmp", "cmd", map[string]string{"K": "a'b"}); err != nil {
		t.Fatalf("SpawnTab: %v", err)
	}
	want := " K='a'\\''b' cmd; exec /bin/bash -i"
	if runLine != want {
		t.Errorf("run line = %q; want %q", runLine, want)
	}
}

// TestSpawnTabPropagatesError verifies a Runner error is returned.
func TestSpawnTabPropagatesError(t *testing.T) {
	pinShell(t, "/bin/bash")
	want := errors.New("ptyxis failed: exit status 1")
	old := Runner
	Runner = func(args []string) error { return want }
	t.Cleanup(func() { Runner = old })

	if err := SpawnTab("t", "/tmp", "echo hi", nil); err == nil || err.Error() != want.Error() {
		t.Errorf("SpawnTab err = %v; want %v", err, want)
	}
}

// TestFocusSessionAlwaysFalse documents that Ptyxis has no tab-addressing
// CLI, so FocusSession reports "not found" without error so the caller
// falls through to its "running elsewhere" path.
func TestFocusSessionAlwaysFalse(t *testing.T) {
	ok, err := FocusSession("36bed74e-655e-465e-98dc-580912372b3d", "claude")
	if ok || err != nil {
		t.Errorf("FocusSession = (%v, %v); want (false, nil)", ok, err)
	}
	// Empty session id is also (false, nil).
	if ok, err := FocusSession("", "claude"); ok || err != nil {
		t.Errorf("FocusSession(empty) = (%v, %v); want (false, nil)", ok, err)
	}
}
