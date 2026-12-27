package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed skills
var skills embed.FS

// hookCommand does nothing on a machine or a branch without the factory: a
// missing guard must not stop all work.
const hookCommand = `command -v factory >/dev/null 2>&1 || exit 0; factory guard --hook`

// skillDirs are where Claude Code, and Codex with the harnesses that follow
// agentskills.io, look for the skills of a person, in every project.
var skillDirs = []string{".claude/skills", ".agents/skills"}

// file is one that the factory writes, with its path under a root.
type file struct {
	path string
	data []byte
}

// installSkills gives every project of this person the factory's skills, or
// with check only reports what differs. They belong to the factory and are
// replaced.
func installSkills(home string, check bool, out io.Writer) error {
	var files []file
	err := fs.WalkDir(skills, "skills", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := skills.ReadFile(path)
		for _, dir := range skillDirs {
			files = append(files, file{dir + strings.TrimPrefix(path, "skills"), data})
		}
		return err
	})
	if err != nil {
		return err
	}
	stale, err := write(home, files, check, out)
	if err != nil {
		return err
	}
	return report(stale, check, "factory skills", out)
}

// install writes what one repository needs, or with check only reports what
// differs. Settings files belong to the project and only gain the hook.
func install(r *repo, check bool, out io.Writer) error {
	var files []file
	for path, matcher := range map[string]string{".claude/settings.json": "Bash|Read", ".codex/hooks.json": "^Bash$"} {
		data, err := withHook(filepath.Join(r.root, path), matcher)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		files = append(files, file{path, data})
	}
	if _, err := os.Stat(filepath.Join(r.root, configPath)); errors.Is(err, fs.ErrNotExist) {
		data, err := pretty(defaults())
		if err != nil {
			return err
		}
		files = append(files, file{configPath, data})
	}
	stale, err := write(r.root, files, check, out)
	if err != nil {
		return err
	}
	changed, err := gitHooks(r, check, out)
	if err != nil {
		return err
	}
	return report(stale || changed, check, "factory install", out)
}

// write brings the files under root up to date and says if any was not.
func write(root string, files []file, check bool, out io.Writer) (stale bool, err error) {
	for _, f := range files {
		full := filepath.Join(root, f.path)
		have, err := os.ReadFile(full)
		if err == nil && bytes.Equal(have, f.data) {
			continue
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return stale, err
		}
		stale = true
		if check {
			fmt.Fprintln(out, "differs:", f.path)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return stale, err
		}
		if err := os.WriteFile(full, f.data, 0o644); err != nil {
			return stale, err
		}
		fmt.Fprintln(out, "wrote:", f.path)
	}
	return stale, nil
}

func report(stale, check bool, command string, out io.Writer) error {
	switch {
	case check && stale:
		fmt.Fprintln(out, "factory: run", command)
		return exit(1)
	case !stale:
		fmt.Fprintln(out, "factory: up to date")
	}
	return nil
}

const prePushHook = "#!/bin/sh\ncommand -v factory >/dev/null 2>&1 || exit 0\nexec factory pre-push\n"

// gitHooks turns on the pre-push rule in this clone, which git never does by
// itself, and says if there was something to turn on. A hook somebody else
// wrote, or a folder shared with other repositories, is never changed.
func gitHooks(r *repo, check bool, out io.Writer) (changed bool, err error) {
	current, _ := git(r.root, "config", "core.hooksPath") // fails when unset
	own := r.cfg.GitHooks
	switch {
	case own == "" || current == own:
	case current != "":
		return false, fmt.Errorf("git takes its hooks from %s, not from %s; remove core.hooksPath to use the repository's", current, own)
	case check:
		fmt.Fprintln(out, "off: git hooks in", own)
		return true, nil
	default:
		if _, err := git(r.root, "config", "core.hooksPath", own); err != nil {
			return false, err
		}
		fmt.Fprintln(out, "on: git hooks in", own)
		changed = true
	}

	dir, err := git(r.root, "rev-parse", "--path-format=absolute", "--git-path", "hooks")
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(filepath.Join(dir, "h")); err == nil && filepath.Base(dir) == "_" {
		dir = filepath.Dir(dir) // husky's own scripts, which run the ones beside them
	}
	path := filepath.Join(dir, "pre-push")
	have, err := os.ReadFile(path)
	switch {
	case err == nil && bytes.Contains(have, []byte("factory pre-push")):
		return changed, nil
	case err == nil:
		return false, fmt.Errorf("%s does not call factory pre-push; add it, with git's input", path)
	case !errors.Is(err, fs.ErrNotExist):
		return false, err
	case own != "" || current != "":
		return false, fmt.Errorf("%s does not exist; create it, and call factory pre-push from it", path)
	case check:
		fmt.Fprintln(out, "off: git pre-push hook")
		return true, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(path, []byte(prePushHook), 0o755); err != nil {
		return false, err
	}
	fmt.Fprintln(out, "on: git pre-push hook")
	return true, nil
}

// withHook returns the settings at path with the guard hook in them, and
// everything else as it was.
func withHook(path, matcher string) ([]byte, error) {
	root := map[string]any{}
	have, err := os.ReadFile(path)
	if err == nil && len(bytes.TrimSpace(have)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(have))
		dec.UseNumber()
		err = dec.Decode(&root)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	if bytes.Contains(have, []byte("factory guard --hook")) {
		return have, nil
	}
	if root == nil { // the file said null
		root = map[string]any{}
	}
	hooks, ok := root["hooks"].(map[string]any)
	if root["hooks"] == nil {
		hooks, ok = map[string]any{}, true
	}
	if !ok {
		return nil, errors.New(`"hooks" is not an object`)
	}
	before, ok := hooks["PreToolUse"].([]any)
	if hooks["PreToolUse"] != nil && !ok {
		return nil, errors.New(`"PreToolUse" is not a list`)
	}
	hooks["PreToolUse"] = append(before, map[string]any{
		"matcher": matcher,
		"hooks":   []any{map[string]any{"type": "command", "command": hookCommand, "timeout": 10}},
	})
	root["hooks"] = hooks
	return pretty(root)
}

func pretty(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return b.Bytes(), err
}
