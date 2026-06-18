// Package ptyxis provides Ptyxis (GNOME's GTK4/VTE terminal, the Fedora
// default) tab spawning via the `ptyxis` CLI. This is flow's Linux
// terminal backend — the macOS backends (terminal/iterm/warp/ghostty)
// all drive osascript, which does not exist on Linux, so before this
// backend `flow do` could not open a tab on a Linux host.
//
// Activated by spawner.Detect() when $PTYXIS_VERSION is set (Ptyxis
// exports it in every shell it spawns), when $FLOW_TERM=ptyxis, or as
// the default backend on Linux.
//
// Mechanism:
//
//	ptyxis --tab -d <cwd> -T <title> -- <shell> -i -c "<env><command>; exec <shell> -i"
//
// `ptyxis --tab` is a client call: it asks the already-running Ptyxis
// instance (D-Bus activated) to open a new tab in its active window and
// returns immediately — so SpawnTab does not block on the session, the
// same non-blocking contract the osascript backends have.
//
// Why a shell with `-i`: the command (e.g. `claude --session-id ...`)
// must run with the user's PATH so harness binaries and tools like
// node-based status lines resolve. Ptyxis spawns tabs from the desktop
// session environment, which does NOT include interactive-shell PATH
// additions (nvm, etc.). Running the command through an *interactive*
// login of the user's $SHELL sources their rc (~/.bashrc / ~/.zshrc),
// restoring the full PATH. The trailing `exec <shell> -i` keeps the tab
// open after the command exits, mirroring macOS Terminal.app's
// `do script` behaviour so a failed launch stays visible.
//
// Unlike the zellij backend, no newline-flattening is needed: the
// command is passed as a single argv element to `<shell> -c`, so an
// embedded multi-line (single-quoted) prompt is a literal string, not a
// sequence of Enter-submitted lines.
//
// This file mirrors the contract of the other backends — same SpawnTab
// signature, same Runner mock var for tests, same ShellQuote helper.
package ptyxis

import (
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
)

// Runner is the function used to execute the ptyxis CLI. Tests override
// this to capture argv without invoking the real binary.
var Runner = func(args []string) error {
	cmd := exec.Command("ptyxis", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("ptyxis failed: %v: %s", err, string(out))
	}
	return nil
}

// loginShell returns the user's shell ($SHELL), falling back to
// /bin/bash. Exposed as a var so tests can pin it deterministically.
var loginShell = func() string {
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	return "/bin/bash"
}

// SpawnTab opens a new Ptyxis tab with the given title, cwd, and
// command. envVars are attached as an inline shell prefix to `command`
// only — present in the spawned process's environment but NOT persisted
// in the tab's shell after the command exits.
//
// The command line is prefixed with a single leading space so shells
// with histignorespace (zsh) / HISTCONTROL=ignorespace (bash) skip
// writing it to history, matching the other backends.
func SpawnTab(title, cwd, command string, envVars map[string]string) error {
	envPrefix := ""
	if len(envVars) > 0 {
		keys := make([]string, 0, len(envVars))
		for k := range envVars {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(envVars))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s=%s", k, ShellQuote(envVars[k])))
		}
		envPrefix = strings.Join(parts, " ") + " "
	}

	shell := loginShell()
	// Leading space -> histignorespace. Trailing `exec <shell> -i` keeps
	// the tab open after the command exits (parity with macOS do script).
	runLine := " " + envPrefix + command + "; exec " + shell + " -i"

	return Runner([]string{"--tab", "-d", cwd, "-T", title, "--", shell, "-i", "-c", runLine})
}

// FocusSession is a no-op for Ptyxis: it returns (false, nil) so the
// caller falls through to its "session running elsewhere" path.
//
// Ptyxis exposes no CLI to enumerate or address individual tabs (there
// is no equivalent of `kitty @ ls` / `zellij action focus-pane-id`),
// and under Wayland an application cannot raise/focus another window's
// tab programmatically. Rather than guess, we report "not found" and
// let flow tell the user to switch to the tab manually (or pass
// --force). The `binary` arg is accepted for signature parity.
func FocusSession(sessionID, binary string) (bool, error) {
	return false, nil
}

// ShellQuote wraps s in single quotes with proper escaping. Same
// implementation as the other backends' ShellQuote.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
