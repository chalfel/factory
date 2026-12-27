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
	"regexp"
	"slices"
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
	if filepath.Base(dir) == "_" {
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
	added := guardHook{matcher, []guardCommand{{"command", hookCommand, 10}}}
	if out, ok := insertHook(have, added); ok {
		return out, nil
	}
	hooks["PreToolUse"] = append(before, added)
	root["hooks"] = hooks
	return pretty(root)
}

type guardHook struct {
	Matcher string         `json:"matcher"`
	Hooks   []guardCommand `json:"hooks"`
}

type guardCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

// insertHook writes the hook into the text of a settings file, so that the
// project's diff shows the hook and nothing else. It gives up on a file where
// one of the places to put it is not there and not simply absent, such as null.
func insertHook(have []byte, h guardHook) ([]byte, bool) {
	first := bytes.IndexByte(have, '{')
	if first < 0 {
		return nil, false
	}
	start, end := first, len(bytes.TrimRight(have, " \t\r\n"))
	var add any = h
	for _, name := range []string{"hooks", "PreToolUse"} {
		from, to, found := member(have[start:end], name)
		if !found {
			switch name {
			case "hooks":
				add = map[string]any{"PreToolUse": []any{h}}
			case "PreToolUse":
				add = []any{h}
			}
			return insert(have, start, end, name, add)
		}
		start, end = start+from, start+to
		if c := have[start]; c != '{' && c != '[' {
			return nil, false
		}
	}
	return insert(have, start, end, "", add)
}

// member finds the value of a key in the text of a JSON object.
func member(object []byte, key string) (start, end int, found bool) {
	dec := json.NewDecoder(bytes.NewReader(object))
	if _, err := dec.Token(); err != nil {
		return 0, 0, false
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return 0, 0, false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return 0, 0, false
		}
		if name == key {
			end = int(dec.InputOffset())
			return end - len(value), end, true
		}
	}
	return 0, 0, false
}

// insert adds a value, under a name in an object, as the last one of the
// object or list at text[start:end], indented as the file is.
func insert(text []byte, start, end int, name string, value any) ([]byte, bool) {
	unit := "  "
	if m := regexp.MustCompile(`^\s*\{\r?\n([ \t]+)"`).FindSubmatch(text); m != nil {
		unit = string(m[1])
	}
	line := text[bytes.LastIndexByte(text[:start], '\n')+1:]
	outer := string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent(outer+unit, unit)
	if err := enc.Encode(value); err != nil {
		return nil, false
	}
	entry := strings.TrimSpace(b.String())
	if name != "" {
		entry = fmt.Sprintf("%q: %s", name, entry)
	}
	inside := bytes.TrimRight(text[start:end-1], " \t\r\n")
	if len(inside) > 1 {
		entry = ",\n" + outer + unit + entry
	} else {
		entry = "\n" + outer + unit + entry
	}
	out := slices.Concat(text[:start], inside, []byte(entry+"\n"+outer), text[end-1:])
	return out, json.Valid(out)
}

func pretty(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return b.Bytes(), err
}
