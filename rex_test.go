package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkName(t *testing.T) {
	for _, c := range []struct {
		work   string
		isFile bool
		want   string
	}{
		{"KD-12", false, "KD-12"},
		{"docs/plans/2026-12-27-sharing.md", true, "sharing"},
		{"--help; rm -rf /", false, "help-rm-rf"},
		{"add a way to find every note that has a colour", false, "add-a-way-to-find-every-note-that-has-a"},
		{"ção", false, "o"},
		{"???", false, "work"},
	} {
		if got := workName(c.work, c.isFile); got != c.want {
			t.Errorf("workName(%q) = %q, want %q", c.work, got, c.want)
		}
	}
}

// fakeRex keeps one line for each call, and one open block.
const fakeRex = `#!/bin/sh
shift
echo "$*" >> "$0.log"
case "$*" in
"ls --json") echo '{"sessions":[{"session_id":"session:1"}]}';;
"block ls"*) cat "$0.blocks" 2>/dev/null || echo '{"blocks":[]}';;
*process) cat "$0.process";;
run*) echo '{"window_id":"window:1","block_ids":["block:9"]}';;
"config check"*) [ ! -e "$0.refuses" ] || { echo 'Error: bad key' >&2; exit 1; };;
esac
`

func rexSandbox(t *testing.T) (s sandbox, fake string, log func() string) {
	s = makeSandbox(t, `{"base":"main"}`)
	fake = filepath.Join(s.bin, "rex")
	if err := os.WriteFile(fake, []byte(fakeRex), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REX_BIN_DIR", s.bin)
	return s, fake, func() string {
		data, _ := os.ReadFile(fake + ".log")
		os.Remove(fake + ".log")
		return string(data)
	}
}

func TestStart(t *testing.T) {
	s, fake, log := rexSandbox(t)
	t.Setenv("REX_BLOCK", "")
	s.want("factory start KD-12", 1, "Rex terminal")
	t.Setenv("REX_BLOCK", "block:1")
	asked := func(want string) {
		t.Helper()
		if got := log(); !strings.Contains(got, want) {
			t.Errorf("rex was not asked for %q:\n%s", want, got)
		}
	}

	s.want("factory start KD-12", 0, "started: repo KD-12 block:9")
	asked("--label repo KD-12 -- claude --worktree KD-12 /factory KD-12\n")
	s.want(`factory start "find; notes" '$(x)'`, 0, "started")
	asked("claude --worktree find-notes-x /factory find; notes $(x)\n")

	// The agent's checkout comes from the base: a file it lacks, or has
	// with other text, is read from here.
	s.write("docs/a.md", "plan\n")
	s.want("factory start docs/a.md", 0, "started")
	asked("/factory " + filepath.Join(s.dir, "docs/a.md"))
	s.commit()
	s.want("cd docs && factory start a.md", 0, "started")
	asked("--worktree a /factory docs/a.md\n")
	s.write("docs/a.md", "changed\n")
	s.want("factory start docs/a.md", 0, "started")
	asked("/factory " + filepath.Join(s.dir, "docs/a.md"))

	put := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(fake+name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(".blocks", `{"blocks":[{"block_id":"block:7","label":"repo KD-12"}]}`)
	put(".process", `{"child":{"pid":1}}`)
	s.want("factory start KD-12", 0, "already open: repo KD-12 block:7")
	if got := log(); strings.Contains(got, "run") {
		t.Errorf("opened a second tab:\n%s", got)
	}
	put(".process", `{"last_exit":{"exit_code":1}}`)
	s.want("factory start KD-12", 0, "started")
	asked("block close -s session:1 block:7\n")

	s.write(configPath, `{"session":["codex","$factory {work}"]}`)
	s.want("factory start KD-3", 0, "started")
	asked("-- codex $factory KD-3\n")
}

func TestInstallRex(t *testing.T) {
	s, fake, _ := rexSandbox(t)
	config := filepath.Join(t.TempDir(), "rex", "init.lua")
	module := filepath.Join(filepath.Dir(config), "factory.lua")
	t.Setenv("REX_CONFIG", config)
	read := func(path string) string {
		data, _ := os.ReadFile(path)
		return string(data)
	}
	refuse := func(yes bool) {
		os.Remove(fake + ".refuses")
		if yes {
			os.WriteFile(fake+".refuses", nil, 0o644)
		}
	}

	refuse(true)
	s.want("factory rex", 1, "bad key")
	if read(config)+read(module) != "" {
		t.Error("left files that Rex refused")
	}
	refuse(false)
	mine := "-- require(\"factory\") one day\nrex.bind(\"cmd+d\", \"pane.split\")"
	os.WriteFile(config, []byte(mine), 0o644)
	s.want("factory rex", 0, "keys:")
	first := read(config)
	if !strings.HasPrefix(first, mine+"\n") || strings.Count(first, "\nrequire(\"factory\")") != 1 {
		t.Errorf("wrong configuration:\n%s", first)
	}
	if read(module) != string(rexActions) {
		t.Error("did not write the actions")
	}
	s.want("factory rex", 0, "wrote:")
	if read(config) != first {
		t.Errorf("changed the configuration again:\n%s", read(config))
	}
	refuse(true)
	os.WriteFile(module, []byte("-- Written by `factory rex`, an old one"), 0o644)
	s.want("factory rex", 1, "nothing changed")
	if !strings.Contains(read(module), "an old one") || read(config) != first {
		t.Error("did not put back what was there")
	}
	os.WriteFile(module, []byte("-- mine"), 0o644)
	s.want("factory rex", 1, "not the factory's")
}
