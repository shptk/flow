// Package tmux provides tmux pane/window spawning via the `tmux` CLI.
// Activated by spawner.Detect() when $TMUX is set (tmux exports $TMUX in
// every shell it spawns) and no higher-priority backend ($ZELLIJ, kitty,
// or an explicit $FLOW_TERM) applies.
//
// Mechanism (default, FLOW_TMUX_SPLIT=h):
//
//  1. tmux split-window -h -P -F '#{pane_id}' -t <$TMUX_PANE> -c <cwd>
//  2. tmux select-pane  -t <new-pane> -T <title>        (best-effort)
//  3. tmux send-keys    -t <new-pane> -l " <env-prefix><flattened-command>"
//  4. tmux send-keys    -t <new-pane> Enter
//
// Step 1 splits the *current* pane (the one this flow process runs in,
// identified by $TMUX_PANE) and prints the new pane's id so the later
// steps target it precisely rather than racing on "the active pane". The
// command is typed into the new pane's PTY via send-keys, mirroring the
// zellij backend's write-chars approach:
//
//   - env vars are folded into an inline shell prefix (present in the
//     command's environment but not persisted in the pane's shell);
//   - embedded newlines are flattened to spaces — the bootstrap prompt is
//     a multi-line numbered list and would otherwise be submitted
//     line-by-line as separate (failing) shell commands;
//   - a single leading space lets shells with histignorespace skip the
//     line, matching the iterm/terminal/zellij backends.
//
// FLOW_TMUX_SPLIT selects the layout:
//
//	h | "" (default)  split-window -h   new pane to the right of the current one
//	v                 split-window -v   new pane below the current one
//	window            new-window -a     new tmux window after the current one
//
// This file mirrors the contract of internal/zellij — same SpawnTab
// signature, the same Runner / RunnerOutput mock vars, and the same
// ShellQuote helper — plus a PSRunner for FocusSession's process→pane
// mapping.
package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Runner executes tmux and folds combined output into the error on
// failure. Tests override this to capture argv without invoking tmux.
var Runner = func(args []string) error {
	cmd := exec.Command("tmux", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("tmux failed: %v: %s", err, string(out))
	}
	return nil
}

// RunnerOutput executes tmux and returns stdout. SpawnTab uses it to read
// the new pane id from `split-window -P`; FocusSession uses it for
// `list-panes`. Separate var from Runner so the read and write paths can
// be mocked independently and existing-style SpawnTab tests stay simple.
var RunnerOutput = func(args []string) ([]byte, error) {
	return exec.Command("tmux", args...).Output()
}

// PSRunner returns `ps -eo pid=,ppid=,args=` output (the trailing `=` on
// each column suppresses the header row). FocusSession uses it to find
// the harness PID carrying the session UUID, then walks its ancestry up
// to a tmux pane's shell PID. Overridable for tests.
var PSRunner = func() ([]byte, error) {
	return exec.Command("ps", "-eo", "pid=,ppid=,args=").Output()
}

// SpawnTab opens the session as a new pane in the current tmux window
// (or a new window when FLOW_TMUX_SPLIT=window), titles it, and types
// `command` into the new pane's PTY.
//
// envVars are attached as an inline shell prefix to `command` only — they
// are present in the spawned process's environment but do NOT persist in
// the pane's shell after the command exits (matching every other backend).
func SpawnTab(title, cwd, command string, envVars map[string]string) error {
	target := os.Getenv("TMUX_PANE") // the pane this flow process runs in
	mode := os.Getenv("FLOW_TMUX_SPLIT")

	out, err := RunnerOutput(spawnArgs(mode, target, cwd, title))
	if err != nil {
		return fmt.Errorf("tmux split-window: %w", err)
	}
	// `-P -F '#{pane_id}'` prints the new pane id (e.g. "%7"). When we
	// have it we target the send-keys precisely; if a very old tmux
	// omitted it we fall back to the active pane (the split just focused
	// the new one, so an untargeted send-keys still lands there).
	pane := strings.TrimSpace(string(out))

	// Best-effort pane title. A no-op visually unless pane-border-status
	// is enabled, but harmless either way. Skipped for window mode, where
	// new-window -n already set the window name.
	if pane != "" && title != "" && mode != "window" {
		_ = Runner([]string{"select-pane", "-t", pane, "-T", title})
	}

	line := " " + envPrefix(envVars) + strings.ReplaceAll(command, "\n", " ")
	// Two send-keys calls: the command typed literally (-l, so nothing in
	// it is interpreted as a key name), then Enter to submit it.
	if err := Runner(sendKeysArgs(pane, "-l", line)); err != nil {
		return err
	}
	return Runner(sendKeysArgs(pane, "Enter"))
}

// spawnArgs builds the tmux argv that creates the new pane/window for the
// given FLOW_TMUX_SPLIT mode. It always requests `-P -F '#{pane_id}'` so
// the caller can target the new pane precisely.
func spawnArgs(mode, target, cwd, title string) []string {
	if mode == "window" {
		args := []string{"new-window", "-P", "-F", "#{pane_id}"}
		if target != "" {
			args = append(args, "-a", "-t", target)
		}
		if title != "" {
			args = append(args, "-n", title)
		}
		if cwd != "" {
			args = append(args, "-c", cwd)
		}
		return args
	}
	dir := "-h" // default: side-by-side, new pane to the right
	if mode == "v" {
		dir = "-v"
	}
	args := []string{"split-window", dir, "-P", "-F", "#{pane_id}"}
	if target != "" {
		args = append(args, "-t", target)
	}
	if cwd != "" {
		args = append(args, "-c", cwd)
	}
	return args
}

// sendKeysArgs builds a `send-keys` argv targeting pane (or the active
// pane when pane is empty), passing the trailing keys verbatim.
func sendKeysArgs(pane string, keys ...string) []string {
	args := []string{"send-keys"}
	if pane != "" {
		args = append(args, "-t", pane)
	}
	return append(args, keys...)
}

// envPrefix renders envVars as a sorted, shell-quoted `KEY=val ` prefix
// (trailing space included) for inlining ahead of the command. Empty when
// there are no vars. Identical contract to the iterm/zellij backends.
func envPrefix(envVars map[string]string) string {
	if len(envVars) == 0 {
		return ""
	}
	keys := make([]string, 0, len(envVars))
	for k := range envVars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(envVars))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, ShellQuote(envVars[k])))
	}
	return strings.Join(parts, " ") + " "
}

// sessionUUIDRowRe matches a process argv carrying a session UUID via
// `--session-id <uuid>` or `--resume <uuid>`, identical in shape to the
// iterm/zellij regexes.
var sessionUUIDRowRe = regexp.MustCompile(
	`(?:--session-id|--resume)[ =]([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-4[0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12})`,
)

// FocusSession finds the tmux pane whose process tree contains a `binary`
// process running with the given session UUID, and focuses it (selecting
// both its window and the pane). Returns (true, nil) on focus, (false,
// nil) if no pane on this tmux server matches, and (false, err) only on a
// backend failure (ps or tmux CLI errored).
//
// Mechanism: scan `ps` for the harness PID carrying the UUID, walk its
// parent chain to collect ancestor PIDs, then match against each pane's
// `#{pane_pid}` (the pane's shell). tmux exposes only the pane's shell
// PID, so the harness — a descendant of that shell — is reached via the
// ancestry walk.
//
// Limitation: matches panes across every session on the current tmux
// server but not across separate servers/sockets. A miss returns (false,
// nil) so the caller falls through to the "running elsewhere" error.
func FocusSession(sessionID, binary string) (bool, error) {
	if sessionID == "" {
		return false, nil
	}
	psOut, err := PSRunner()
	if err != nil {
		return false, fmt.Errorf("ps: %w", err)
	}
	rows := parsePS(psOut)
	matchPID, ok := harnessPID(rows, sessionID, binary)
	if !ok {
		return false, nil
	}
	ancestors := ancestorSet(rows, matchPID)

	paneOut, err := RunnerOutput([]string{"list-panes", "-a", "-F", "#{pane_id} #{pane_pid}"})
	if err != nil {
		return false, fmt.Errorf("tmux list-panes: %w", err)
	}
	pane := paneForAncestors(paneOut, ancestors)
	if pane == "" {
		return false, nil
	}
	if err := Runner([]string{"select-window", "-t", pane}); err != nil {
		return false, fmt.Errorf("tmux select-window: %w", err)
	}
	if err := Runner([]string{"select-pane", "-t", pane}); err != nil {
		return false, fmt.Errorf("tmux select-pane: %w", err)
	}
	return true, nil
}

// procRow is one parsed `ps` line: pid, its parent, and the full argv.
type procRow struct {
	pid, ppid int
	args      string
}

// parsePS parses `ps -eo pid=,ppid=,args=` output into rows, skipping any
// line that doesn't have a numeric pid+ppid and an argv.
func parsePS(out []byte) []procRow {
	var rows []procRow
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			continue
		}
		rows = append(rows, procRow{pid: pid, ppid: ppid, args: strings.Join(fields[2:], " ")})
	}
	return rows
}

// harnessPID returns the pid of the first process mentioning `binary` and
// carrying the given session UUID in its argv (case-insensitive).
func harnessPID(rows []procRow, sessionID, binary string) (int, bool) {
	needle := strings.ToLower(sessionID)
	for _, r := range rows {
		if !strings.Contains(r.args, binary) {
			continue
		}
		m := sessionUUIDRowRe.FindStringSubmatch(r.args)
		if len(m) < 2 || strings.ToLower(m[1]) != needle {
			continue
		}
		return r.pid, true
	}
	return 0, false
}

// ancestorSet returns pid and all of its ancestors (walking ppid links),
// guarding against cycles and missing rows.
func ancestorSet(rows []procRow, pid int) map[int]bool {
	parent := make(map[int]int, len(rows))
	for _, r := range rows {
		parent[r.pid] = r.ppid
	}
	set := map[int]bool{}
	for p := pid; p > 0 && !set[p]; {
		set[p] = true
		next, ok := parent[p]
		if !ok || next == p {
			break
		}
		p = next
	}
	return set
}

// paneForAncestors returns the pane id from `list-panes -F '#{pane_id}
// #{pane_pid}'` output whose pane_pid is in the ancestor set, or "".
func paneForAncestors(out []byte, ancestors map[int]bool) string {
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pp, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		if ancestors[pp] {
			return fields[0]
		}
	}
	return ""
}

// ShellQuote wraps s in single quotes with proper escaping. Same contract
// as iterm.ShellQuote / zellij.ShellQuote.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
