package tmux

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// stubSpawn replaces RunnerOutput (the split-window/new-window call) and
// Runner (select-pane + send-keys), capturing every Runner argv. The
// RunnerOutput stub returns a fixed pane id so SpawnTab can target it.
func stubSpawn(t *testing.T, paneID string) *[][]string {
	t.Helper()
	var calls [][]string

	oldRO := RunnerOutput
	RunnerOutput = func(args []string) ([]byte, error) {
		calls = append(calls, append([]string{"<out>"}, args...))
		return []byte(paneID + "\n"), nil
	}
	t.Cleanup(func() { RunnerOutput = oldRO })

	oldR := Runner
	Runner = func(args []string) error {
		calls = append(calls, append([]string(nil), args...))
		return nil
	}
	t.Cleanup(func() { Runner = oldR })

	return &calls
}

// TestSpawnTabDefaultSplit verifies the default (FLOW_TMUX_SPLIT unset)
// horizontal split targeted at $TMUX_PANE, then the select-pane title and
// the two send-keys (literal command, then Enter).
func TestSpawnTabDefaultSplit(t *testing.T) {
	t.Setenv("TMUX_PANE", "%1")
	t.Setenv("FLOW_TMUX_SPLIT", "")
	calls := stubSpawn(t, "%3")

	if err := SpawnTab("my-task", "/tmp", "echo hi", nil); err != nil {
		t.Fatalf("SpawnTab: %v", err)
	}

	want := [][]string{
		{"<out>", "split-window", "-h", "-P", "-F", "#{pane_id}", "-t", "%1", "-c", "/tmp"},
		{"select-pane", "-t", "%3", "-T", "my-task"},
		{"send-keys", "-t", "%3", "-l", " echo hi"},
		{"send-keys", "-t", "%3", "Enter"},
	}
	if len(*calls) != len(want) {
		t.Fatalf("got %d calls, want %d: %v", len(*calls), len(want), *calls)
	}
	for i := range want {
		if !slices.Equal((*calls)[i], want[i]) {
			t.Errorf("call[%d] = %v; want %v", i, (*calls)[i], want[i])
		}
	}
}

// TestSpawnTabVerticalSplit — FLOW_TMUX_SPLIT=v uses split-window -v.
func TestSpawnTabVerticalSplit(t *testing.T) {
	t.Setenv("TMUX_PANE", "%1")
	t.Setenv("FLOW_TMUX_SPLIT", "v")
	calls := stubSpawn(t, "%4")

	if err := SpawnTab("t", "/tmp", "echo hi", nil); err != nil {
		t.Fatalf("SpawnTab: %v", err)
	}
	wantSplit := []string{"<out>", "split-window", "-v", "-P", "-F", "#{pane_id}", "-t", "%1", "-c", "/tmp"}
	if !slices.Equal((*calls)[0], wantSplit) {
		t.Errorf("split call = %v; want %v", (*calls)[0], wantSplit)
	}
}

// TestSpawnTabWindowMode — FLOW_TMUX_SPLIT=window uses new-window (after
// the current window, named with the title) and skips the select-pane
// title call (new-window -n already named the window).
func TestSpawnTabWindowMode(t *testing.T) {
	t.Setenv("TMUX_PANE", "%1")
	t.Setenv("FLOW_TMUX_SPLIT", "window")
	calls := stubSpawn(t, "%9")

	if err := SpawnTab("proj/task", "/repo", "claude --resume abc", nil); err != nil {
		t.Fatalf("SpawnTab: %v", err)
	}
	wantNew := []string{"<out>", "new-window", "-P", "-F", "#{pane_id}", "-a", "-t", "%1", "-n", "proj/task", "-c", "/repo"}
	if !slices.Equal((*calls)[0], wantNew) {
		t.Errorf("new-window call = %v; want %v", (*calls)[0], wantNew)
	}
	for _, c := range *calls {
		if len(c) > 0 && c[0] == "select-pane" {
			t.Errorf("window mode should not call select-pane; got %v", c)
		}
	}
	// Still types the command + Enter.
	wantSend := []string{"send-keys", "-t", "%9", "-l", " claude --resume abc"}
	if !slices.Equal((*calls)[1], wantSend) {
		t.Errorf("send-keys = %v; want %v", (*calls)[1], wantSend)
	}
}

// TestSpawnTabEnvVarsSorted — env vars are emitted alphabetically, each
// shell-quoted, space-separated, ahead of the command, with a leading
// space for histignorespace. Same contract as the zellij backend.
func TestSpawnTabEnvVarsSorted(t *testing.T) {
	t.Setenv("TMUX_PANE", "%1")
	t.Setenv("FLOW_TMUX_SPLIT", "")
	calls := stubSpawn(t, "%2")

	env := map[string]string{"FLOW_ROOT": "/data/flow", "BAR": "v"}
	if err := SpawnTab("t", "/repo", "claude --resume abc", env); err != nil {
		t.Fatalf("SpawnTab: %v", err)
	}
	var line string
	for _, c := range *calls {
		if len(c) >= 4 && c[0] == "send-keys" && c[3] == "-l" {
			line = c[4]
		}
	}
	want := " BAR='v' FLOW_ROOT='/data/flow' claude --resume abc"
	if line != want {
		t.Errorf("send-keys literal = %q; want %q", line, want)
	}
}

// TestSpawnTabFlattensNewlines — embedded newlines in the command are
// flattened to spaces before send-keys, so a multi-line bootstrap prompt
// is typed as a single line rather than submitted line-by-line.
func TestSpawnTabFlattensNewlines(t *testing.T) {
	t.Setenv("TMUX_PANE", "%1")
	t.Setenv("FLOW_TMUX_SPLIT", "")
	calls := stubSpawn(t, "%2")

	cmd := "claude --session-id abc 'line1\nline2\nline3'"
	if err := SpawnTab("t", "/tmp", cmd, nil); err != nil {
		t.Fatalf("SpawnTab: %v", err)
	}
	var line string
	for _, c := range *calls {
		if len(c) >= 5 && c[0] == "send-keys" && c[3] == "-l" {
			line = c[4]
		}
	}
	want := " claude --session-id abc 'line1 line2 line3'"
	if line != want {
		t.Errorf("literal line = %q; want %q", line, want)
	}
	if strings.Contains(line, "\n") {
		t.Errorf("literal line still contains a newline: %q", line)
	}
}

// TestSpawnTabNoPaneTarget — with $TMUX_PANE unset, the split and
// send-keys omit `-t` and tmux uses the active pane.
func TestSpawnTabNoPaneTarget(t *testing.T) {
	t.Setenv("TMUX_PANE", "")
	t.Setenv("FLOW_TMUX_SPLIT", "")
	calls := stubSpawn(t, "%7")

	if err := SpawnTab("t", "/tmp", "echo hi", nil); err != nil {
		t.Fatalf("SpawnTab: %v", err)
	}
	split := (*calls)[0]
	if slices.Contains(split, "-t") {
		t.Errorf("split should omit -t when TMUX_PANE unset: %v", split)
	}
	// send-keys still targets the captured pane id from -P.
	send := (*calls)[2]
	want := []string{"send-keys", "-t", "%7", "-l", " echo hi"}
	if !slices.Equal(send, want) {
		t.Errorf("send-keys = %v; want %v", send, want)
	}
}

// TestSpawnTabPropagatesSplitError — a split-window failure is returned
// and no send-keys is attempted.
func TestSpawnTabPropagatesSplitError(t *testing.T) {
	t.Setenv("TMUX_PANE", "%1")
	t.Setenv("FLOW_TMUX_SPLIT", "")

	oldRO := RunnerOutput
	RunnerOutput = func(args []string) ([]byte, error) {
		return nil, errors.New("no server running")
	}
	t.Cleanup(func() { RunnerOutput = oldRO })

	runnerCalled := false
	oldR := Runner
	Runner = func(args []string) error { runnerCalled = true; return nil }
	t.Cleanup(func() { Runner = oldR })

	if err := SpawnTab("t", "/tmp", "echo hi", nil); err == nil {
		t.Fatal("expected error, got nil")
	}
	if runnerCalled {
		t.Error("Runner should not be called after split-window fails")
	}
}

// ----- FocusSession -----

const psSample = `   50    1 /usr/bin/zsh
  100   50 -zsh
  200  100 claude --resume %s --dangerously-skip-permissions
  300    1 tmux`

func stubFocus(t *testing.T, ps string, paneList string) *[][]string {
	t.Helper()
	var runnerCalls [][]string

	oldPS := PSRunner
	PSRunner = func() ([]byte, error) { return []byte(ps), nil }
	t.Cleanup(func() { PSRunner = oldPS })

	oldRO := RunnerOutput
	RunnerOutput = func(args []string) ([]byte, error) { return []byte(paneList), nil }
	t.Cleanup(func() { RunnerOutput = oldRO })

	oldR := Runner
	Runner = func(args []string) error {
		runnerCalls = append(runnerCalls, append([]string(nil), args...))
		return nil
	}
	t.Cleanup(func() { Runner = oldR })

	return &runnerCalls
}

func TestFocusSessionEmptyID(t *testing.T) {
	psCalled := false
	oldPS := PSRunner
	PSRunner = func() ([]byte, error) { psCalled = true; return nil, nil }
	t.Cleanup(func() { PSRunner = oldPS })

	focused, err := FocusSession("", "claude")
	if focused || err != nil {
		t.Errorf("got (%v, %v); want (false, nil)", focused, err)
	}
	if psCalled {
		t.Error("PSRunner should not be called for empty session id")
	}
}

// TestFocusSessionMatchesAndFocuses — claude (pid 200) runs the UUID; its
// shell parent (pid 100) is pane %5's pane_pid, so FocusSession selects
// window then pane %5.
func TestFocusSessionMatchesAndFocuses(t *testing.T) {
	const uuid = "c18a6fe7-7cb0-4875-93d5-6ad1e9785763"
	ps := strings.Replace(psSample, "%s", uuid, 1)
	calls := stubFocus(t, ps, "%2 999\n%5 100\n")

	focused, err := FocusSession(uuid, "claude")
	if err != nil {
		t.Fatalf("FocusSession: %v", err)
	}
	if !focused {
		t.Fatal("expected focused=true")
	}
	want := [][]string{
		{"select-window", "-t", "%5"},
		{"select-pane", "-t", "%5"},
	}
	if len(*calls) != 2 || !slices.Equal((*calls)[0], want[0]) || !slices.Equal((*calls)[1], want[1]) {
		t.Errorf("focus calls = %v; want %v", *calls, want)
	}
}

// TestFocusSessionDirectChild — claude IS the pane command (pane_pid is
// claude's own pid), so the ancestry walk matches on the pid itself.
func TestFocusSessionDirectChild(t *testing.T) {
	const uuid = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	ps := "  200    1 claude --session-id " + uuid
	calls := stubFocus(t, ps, "%8 200\n")

	focused, err := FocusSession(uuid, "claude")
	if err != nil || !focused {
		t.Fatalf("got (%v, %v); want (true, nil)", focused, err)
	}
	if !slices.Equal((*calls)[0], []string{"select-window", "-t", "%8"}) {
		t.Errorf("select-window = %v", (*calls)[0])
	}
}

// TestFocusSessionUUIDCaseInsensitive — uppercase query matches the
// lowercase argv.
func TestFocusSessionUUIDCaseInsensitive(t *testing.T) {
	const lower = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	const upper = "AAAAAAAA-BBBB-4CCC-8DDD-EEEEEEEEEEEE"
	ps := strings.Replace(psSample, "%s", lower, 1)
	stubFocus(t, ps, "%5 100\n")

	focused, err := FocusSession(upper, "claude")
	if err != nil || !focused {
		t.Errorf("uppercase UUID should match; got (%v, %v)", focused, err)
	}
}

// TestFocusSessionNoHarnessMatch — no process carries the UUID, so no
// tmux calls happen and the result is (false, nil).
func TestFocusSessionNoHarnessMatch(t *testing.T) {
	ps := strings.Replace(psSample, "%s", "11111111-2222-4333-8444-555555555555", 1)
	calls := stubFocus(t, ps, "%5 100\n")

	focused, err := FocusSession("99999999-2222-4333-8444-555555555555", "claude")
	if focused || err != nil {
		t.Errorf("got (%v, %v); want (false, nil)", focused, err)
	}
	if len(*calls) != 0 {
		t.Errorf("no tmux calls expected; got %v", *calls)
	}
}

// TestFocusSessionPaneNotFound — the harness matches but no pane's
// pane_pid is in its ancestry (e.g. running outside tmux), so (false, nil)
// and no select calls.
func TestFocusSessionPaneNotFound(t *testing.T) {
	const uuid = "c18a6fe7-7cb0-4875-93d5-6ad1e9785763"
	ps := strings.Replace(psSample, "%s", uuid, 1)
	calls := stubFocus(t, ps, "%2 4242\n%3 4243\n")

	focused, err := FocusSession(uuid, "claude")
	if focused || err != nil {
		t.Errorf("got (%v, %v); want (false, nil)", focused, err)
	}
	if len(*calls) != 0 {
		t.Errorf("no select calls expected; got %v", *calls)
	}
}

func TestFocusSessionPSError(t *testing.T) {
	oldPS := PSRunner
	PSRunner = func() ([]byte, error) { return nil, errors.New("ps boom") }
	t.Cleanup(func() { PSRunner = oldPS })

	focused, err := FocusSession("c18a6fe7-7cb0-4875-93d5-6ad1e9785763", "claude")
	if focused || err == nil {
		t.Errorf("got (%v, %v); want (false, non-nil)", focused, err)
	}
}

func TestFocusSessionListPanesError(t *testing.T) {
	const uuid = "c18a6fe7-7cb0-4875-93d5-6ad1e9785763"
	ps := strings.Replace(psSample, "%s", uuid, 1)

	oldPS := PSRunner
	PSRunner = func() ([]byte, error) { return []byte(ps), nil }
	t.Cleanup(func() { PSRunner = oldPS })

	oldRO := RunnerOutput
	RunnerOutput = func(args []string) ([]byte, error) { return nil, errors.New("list-panes boom") }
	t.Cleanup(func() { RunnerOutput = oldRO })

	focused, err := FocusSession(uuid, "claude")
	if focused || err == nil {
		t.Errorf("got (%v, %v); want (false, non-nil)", focused, err)
	}
}

func TestShellQuote(t *testing.T) {
	cases := []struct{ in, want string }{
		{"plain", "'plain'"},
		{"with space", "'with space'"},
		{"with'quote", `'with'\''quote'`},
	}
	for _, tc := range cases {
		if got := ShellQuote(tc.in); got != tc.want {
			t.Errorf("ShellQuote(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
}
