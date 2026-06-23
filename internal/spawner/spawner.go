// Package spawner picks a terminal backend (zellij, kitty, Ptyxis, Warp,
// iTerm2, Ghostty, or macOS Terminal.app) at runtime and forwards
// SpawnTab to it.
//
// Selection priority (highest first):
//
//	$ZELLIJ set                                    → internal/zellij
//	$KITTY_WINDOW_ID set or $TERM=xterm-kitty      → internal/kitty
//	$FLOW_TERM=<valid backend>                     → that backend (user override)
//	$TMUX set                                      → internal/tmux
//	                                                 (split a pane in the
//	                                                 current tmux window)
//	TERM_PROGRAM=WarpTerminal                      → internal/warp
//	TERM_PROGRAM=Apple_Terminal                    → internal/terminal
//	TERM_PROGRAM=iTerm.app                         → internal/iterm
//	TERM_PROGRAM=ghostty                           → internal/ghostty
//	anything else (or unset)                       → internal/ptyxis on Linux
//	                                                 (Fedora's default terminal;
//	                                                 also self-IDs via
//	                                                 $PTYXIS_VERSION),
//	                                                 internal/iterm on macOS
//
// $FLOW_TERM=ptyxis is also a valid explicit override (e.g. to force the
// Ptyxis backend from a non-Ptyxis Linux terminal). $FLOW_TERM=tmux is
// likewise valid.
//
// $ZELLIJ and kitty's per-window markers win over $FLOW_TERM because if
// the user is inside a session-manager terminal, that's where their
// workflow lives — the host terminal is a substrate detail. $FLOW_TERM
// lets users on non-standard hosts (tmux inside Warp, shell-script
// invocations, Hyper, wezterm, etc.) opt into a specific backend
// without relying on TERM_PROGRAM. Unknown values silently fall
// through to TERM_PROGRAM detection.
//
// $TMUX is checked AFTER $FLOW_TERM (not before, like $ZELLIJ) so the
// documented escape hatch above keeps working — a tmux-inside-Warp user
// who set $FLOW_TERM=warp still gets Warp. But it's checked BEFORE
// TERM_PROGRAM so a plain tmux session (which reports TERM_PROGRAM=tmux,
// previously falling through to ptyxis/iTerm and popping a detached
// window) instead opens a pane in the current tmux window.
//
// The Override var lets tests pin the backend deterministically without
// having to set env vars via t.Setenv.
package spawner

import (
	"flow/internal/ghostty"
	"flow/internal/iterm"
	"flow/internal/kitty"
	"flow/internal/ptyxis"
	"flow/internal/terminal"
	"flow/internal/tmux"
	"flow/internal/warp"
	"flow/internal/zellij"
	"os"
	"runtime"
)

// Backend identifies which terminal app a SpawnTab call targets.
type Backend string

const (
	BackendITerm    Backend = "iterm"
	BackendTerminal Backend = "terminal"
	BackendZellij   Backend = "zellij"
	BackendKitty    Backend = "kitty"
	BackendWarp     Backend = "warp"
	BackendGhostty  Backend = "ghostty"
	BackendPtyxis   Backend = "ptyxis"
	BackendTmux     Backend = "tmux"
)

// Override, if non-empty, forces a backend regardless of env vars.
// Used by tests; production code should leave it as "".
var Override Backend

// BackgroundOverride, if non-nil, forces IsBackground's result
// regardless of $FLOW_TERM. Used by tests; production code leaves it nil.
var BackgroundOverride *bool

// IsBackground reports whether flow should spawn this session as a
// terminal-free background agent ($FLOW_TERM=bg) rather than opening a
// terminal tab. bg mode is NOT a terminal backend — it bypasses SpawnTab
// entirely (see do.go's bg branch), so it lives in its own predicate
// rather than as a Detect() case. The match is exact and case-sensitive,
// mirroring Detect's $FLOW_TERM handling.
func IsBackground() bool {
	if BackgroundOverride != nil {
		return *BackgroundOverride
	}
	return os.Getenv("FLOW_TERM") == "bg"
}

// Detect returns the backend that SpawnTab will use for the current
// process environment. Exposed so callers (and tests) can inspect the
// choice without spawning.
func Detect() Backend {
	if Override != "" {
		return Override
	}
	if os.Getenv("ZELLIJ") != "" {
		return BackendZellij
	}
	if os.Getenv("KITTY_WINDOW_ID") != "" || os.Getenv("TERM") == "xterm-kitty" {
		return BackendKitty
	}
	if v := os.Getenv("FLOW_TERM"); v != "" {
		switch Backend(v) {
		case BackendITerm, BackendTerminal, BackendZellij, BackendKitty, BackendWarp, BackendGhostty, BackendPtyxis, BackendTmux:
			return Backend(v)
		}
		// Unknown value falls through to TERM_PROGRAM detection.
	}
	// Inside tmux (which exports $TMUX in every pane) the natural place
	// for a new session is a pane in the current window. Checked after
	// $FLOW_TERM (preserving the escape hatch) but before TERM_PROGRAM
	// (so plain tmux no longer falls through to ptyxis/iTerm).
	if os.Getenv("TMUX") != "" {
		return BackendTmux
	}
	switch os.Getenv("TERM_PROGRAM") {
	case "Apple_Terminal":
		return BackendTerminal
	case "iTerm.app":
		return BackendITerm
	case "WarpTerminal":
		return BackendWarp
	case "ghostty":
		return BackendGhostty
	default:
		// No explicit TERM_PROGRAM / FLOW_TERM / session-manager match.
		// The osascript backends (iterm/terminal/warp/ghostty) only work
		// on macOS, so on Linux fall back to the Ptyxis backend — Fedora's
		// default terminal, which also self-identifies via $PTYXIS_VERSION.
		// Keep the historical iTerm default on macOS.
		if runtime.GOOS == "linux" || os.Getenv("PTYXIS_VERSION") != "" {
			return BackendPtyxis
		}
		return BackendITerm
	}
}

// SpawnTab opens a tab in the auto-detected backend. The contract
// matches every backend's SpawnTab.
func SpawnTab(title, cwd, command string, envVars map[string]string) error {
	switch Detect() {
	case BackendZellij:
		return zellij.SpawnTab(title, cwd, command, envVars)
	case BackendKitty:
		return kitty.SpawnTab(title, cwd, command, envVars)
	case BackendTerminal:
		return terminal.SpawnTab(title, cwd, command, envVars)
	case BackendWarp:
		return warp.SpawnTab(title, cwd, command, envVars)
	case BackendGhostty:
		return ghostty.SpawnTab(title, cwd, command, envVars)
	case BackendPtyxis:
		return ptyxis.SpawnTab(title, cwd, command, envVars)
	case BackendTmux:
		return tmux.SpawnTab(title, cwd, command, envVars)
	default:
		return iterm.SpawnTab(title, cwd, command, envVars)
	}
}

// FocusSession tries to focus an existing tab/pane that is already
// running the named harness binary with the given session UUID. The
// `binary` arg is the harness's executable name (e.g. "claude",
// "codex", "gemini") — backends use it to filter the process table
// down to relevant rows. Returns (true, nil) on focus, (false, nil)
// if no matching tab was found in the active backend, and
// (false, err) only on a backend failure.
//
// Callers should treat (false, nil) as "fall through" — typically by
// surfacing the existing "session running elsewhere" error so the
// user knows to switch manually or pass --force.
//
// Backend dispatch mirrors SpawnTab:
//   - Zellij: list-panes JSON match on pane_command + focus-pane-id
//   - Kitty: `kitty @ ls` JSON match on foreground_processes cmdline + focus-window
//   - Terminal.app: pid → tty via ps, then osascript walk
//   - iTerm2 (default): pid → tty via ps, then osascript walk
func FocusSession(sessionID, binary string) (bool, error) {
	switch Detect() {
	case BackendZellij:
		return zellij.FocusSession(sessionID, binary)
	case BackendKitty:
		return kitty.FocusSession(sessionID, binary)
	case BackendTerminal:
		return terminal.FocusSession(sessionID, binary)
	case BackendPtyxis:
		return ptyxis.FocusSession(sessionID, binary)
	case BackendTmux:
		return tmux.FocusSession(sessionID, binary)
	default:
		return iterm.FocusSession(sessionID, binary)
	}
}

// ShellQuote is re-exported so callers don't need to import the chosen
// backend just to quote a value before handing it to SpawnTab. All
// backends quote identically (POSIX single-quote with embedded-quote
// escape), so we delegate to iterm's implementation.
func ShellQuote(s string) string {
	return iterm.ShellQuote(s)
}
