package ai

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// A desktop app opened from Finder or the Dock inherits launchd's minimal PATH, not the one the
// user's shell builds, so a CLI installed with npm under mise or nvm, or with Homebrew, is
// "missing" although the terminal finds it. The fix (as in CodeFlow's discovery.go) is to search
// the directories installers are known to write into as well as the inherited PATH, and to hand
// the same list to the child as its PATH: `claude` is a Node script, and found without `node` beside
// it, it fails.

// installDirs are the known install locations, globs expanded; absent ones are skipped.
func installDirs(home string, system []string) []string {
	if runtime.GOOS == "windows" {
		return existing([]string{
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".claude", "local"),
			filepath.Join(os.Getenv("APPDATA"), "npm"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "agy", "bin"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "OpenAI", "Codex", "bin"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Ollama"),
		})
	}
	dirs := []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".claude", "local"),
		filepath.Join(home, ".local", "share", "mise", "shims"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, "Library", "pnpm"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".volta", "bin"),
	}
	// Version managers keep one bin per installed Node; the newest sorts last.
	for _, pattern := range []string{
		filepath.Join(home, ".local", "share", "mise", "installs", "node", "*", "bin"),
		filepath.Join(home, ".nvm", "versions", "node", "*", "bin"),
	} {
		matches, _ := filepath.Glob(pattern) // a malformed pattern is impossible here
		slices.Reverse(matches)
		dirs = append(dirs, matches...)
	}
	return existing(append(dirs, system...))
}

// systemDirs are Homebrew's, both architectures (the Ollama app links its CLI there too).
var systemDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

func existing(dirs []string) []string {
	out := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if dir == "" || dir == string(os.PathSeparator) || slices.Contains(out, dir) {
			continue
		}
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			out = append(out, dir)
		}
	}
	return out
}

// searchDirs is where binaries are looked for: the inherited PATH first — when the app is started
// from a terminal it is the person's own order, and an old npm copy must not shadow the one their
// shell runs — then the install dirs, which are what a Finder-launched app actually finds.
func searchDirs(home, inheritedPath string, system []string) []string {
	var dirs []string
	for _, entry := range filepath.SplitList(inheritedPath) {
		if entry != "" && !slices.Contains(dirs, entry) {
			dirs = append(dirs, entry)
		}
	}
	for _, dir := range installDirs(home, system) {
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

var windowsExtensions = []string{".exe", ".cmd", ".bat"}

// findBinary answers the absolute path of name in dirs, or "" when it is not there.
func findBinary(name string, dirs []string) string {
	for _, dir := range dirs {
		candidates := []string{filepath.Join(dir, name)}
		if runtime.GOOS == "windows" {
			candidates = candidates[:0]
			for _, ext := range windowsExtensions {
				candidates = append(candidates, filepath.Join(dir, name+ext))
			}
		}
		for _, candidate := range candidates {
			if isExecutable(candidate) {
				return candidate
			}
		}
	}
	return ""
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o111 != 0
}

// childPath is the PATH a CLI runs with: its own directory first (where `node` sits beside a
// version-managed `claude`), then the search dirs.
func childPath(binary string, dirs []string) string {
	all := append([]string{filepath.Dir(binary)}, dirs...)
	return strings.Join(slices.Compact(all), string(os.PathListSeparator))
}
