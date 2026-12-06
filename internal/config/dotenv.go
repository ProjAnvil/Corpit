package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// LoadDotEnv loads KEY=VALUE pairs from a .env file into the process
// environment. Already-set variables are NEVER overwritten — real
// environment wins over the file (12-factor precedence). It is
// best-effort by design: callers use it at startup for convenience
// (LLM provider credentials etc.) and must not fail boot over a missing
// or malformed file.
//
// Lookup order when no explicit paths are given: the executable's working
// directory, then upwards until a directory containing go.mod or .git is
// found (repo root). The first existing .env wins.
//
// Parsing rules mirror the eval harness's loader (tests/eval/eval_config.go):
// blank lines and #-comments are skipped, values are split on the first
// '=', trimmed, and surrounding quotes are stripped.
func LoadDotEnv(paths ...string) int {
	file := findDotEnv(paths)
	if file == "" {
		return 0
	}
	f, err := os.Open(file)
	if err != nil {
		return 0
	}
	defer f.Close()

	loaded := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue // real env wins over the file
		}
		if err := os.Setenv(key, val); err != nil {
			continue
		}
		loaded++
	}
	return loaded
}

// findDotEnv resolves which .env to load: the first existing path among
// the explicit ones, else CWD walking up to the repo root. When explicit
// paths were given but none exists, there is NO walk-up substitution — an
// operator who named a file meant that file.
func findDotEnv(paths []string) string {
	explicit := false
	for _, p := range paths {
		if p == "" {
			continue
		}
		explicit = true
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	if explicit {
		return ""
	}
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		candidate := filepath.Join(dir, ".env")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return "" // repo root reached, no .env anywhere on the way
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
