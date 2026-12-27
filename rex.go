package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Rex is the terminal whose tabs hold the agents: https://www.superlogical.com/rex

//go:embed rex.lua
var rexActions []byte

const rexKeys = `
-- The factory's actions, from factory.lua. Change the keys as you like.
require("factory")
rex.bind("alt+cmd+g", "factory")
rex.bind("alt+shift+cmd+g", "factory_split")
`

var errNoRex = errors.New("run this in a pane of the Rex terminal")

func inRex() bool { return os.Getenv("REX_BLOCK") != "" }

func rexProgram() string {
	// Rex's own copy matches the server that this pane is in.
	if dir := os.Getenv("REX_BIN_DIR"); dir != "" {
		return filepath.Join(dir, "rex")
	}
	if path, err := exec.LookPath("rex"); err == nil {
		return path
	}
	return "/Applications/Rex.app/Contents/Helpers/Rex Server.rex/Contents/MacOS/rex"
}

func rex(args ...string) ([]byte, error) {
	cmd := exec.Command(rexProgram(), append([]string{"--autostart=false"}, args...)...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		said, _, _ := strings.Cut(stderr.String(), "\nUsage:")
		if said = strings.TrimPrefix(strings.TrimSpace(said), "Error: "); said != "" {
			err = errors.New(said)
		}
		return nil, fmt.Errorf("rex %s: %w", strings.Join(args[:min(2, len(args))], " "), err)
	}
	return out.Bytes(), nil
}

// started is the tab of an agent.
type started struct {
	label, block string
	already      bool // it was open before
}

var (
	planDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}-`)
	notName  = regexp.MustCompile(`[^A-Za-z0-9]+`)
)

// workName is short and safe for a folder, a branch and a tab.
func workName(work string, isFile bool) string {
	if isFile {
		work = strings.TrimSuffix(filepath.Base(work), filepath.Ext(work))
		work = planDate.ReplaceAllString(work, "")
	}
	name := strings.Trim(notName.ReplaceAllString(work, "-"), "-")
	if len(name) > 40 {
		name = name[:40]
		if cut := strings.LastIndex(name, "-"); cut > 0 {
			name = name[:cut]
		}
	}
	if name == "" {
		return "work"
	}
	return name
}

// start gives the work to an agent in a tab of this Rex session, and leaves
// the focus where it is. The same work is never given twice.
func start(r *repo, dir, work string) (started, error) {
	if !inRex() {
		return started{}, errNoRex
	}
	path := work
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, work)
	}
	info, err := os.Stat(path)
	isFile := err == nil && info.Mode().IsRegular()
	name := workName(work, isFile)
	if isFile {
		// The agent has a checkout of its own, which may not have the file.
		work = path
		if real, err := filepath.EvalSymlinks(path); err == nil {
			if rel, err := filepath.Rel(r.root, real); err == nil && filepath.IsLocal(rel) {
				rel = filepath.ToSlash(rel)
				theirs, errTheirs := git(r.root, "rev-parse", r.cfg.Base+":"+rel)
				mine, errMine := git(r.root, "hash-object", "--", rel)
				if errTheirs == nil && errMine == nil && theirs == mine {
					work = rel
				}
			}
		}
	}
	tab := started{label: filepath.Base(filepath.Dir(r.gitDir)) + " " + name}
	if tab.block, err = openTab(tab.label); err != nil {
		return tab, err
	}
	if tab.block != "" {
		tab.already = true
		return tab, nil
	}
	args := []string{"run", "--focus=false", "--keep-open", "--interactive", "--json",
		"--env", "PATH", "--cwd", filepath.Dir(r.gitDir), "--label", tab.label, "--"}
	for _, a := range r.cfg.session() {
		args = append(args, strings.NewReplacer("{name}", name, "{work}", work).Replace(a))
	}
	out, err := rex(args...)
	if err != nil {
		return tab, err
	}
	var made struct {
		Window string   `json:"window_id"`
		Blocks []string `json:"block_ids"`
	}
	if err := json.Unmarshal(out, &made); err != nil || len(made.Blocks) == 0 {
		return tab, fmt.Errorf("rex run: unexpected answer %.200s", out)
	}
	tab.block = made.Blocks[0]
	_, err = rex("window", "rename", made.Window, tab.label)
	return tab, err
}

// openTab is the block with this label whose program still runs. It closes
// one that only shows how its program ended.
func openTab(label string) (string, error) {
	out, err := rex("ls", "--json")
	if err != nil {
		return "", err
	}
	var all struct {
		Sessions []struct {
			ID string `json:"session_id"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(out, &all); err != nil {
		return "", fmt.Errorf("rex ls: %w", err)
	}
	for _, session := range all.Sessions {
		out, err := rex("block", "ls", "-s", session.ID, "--json")
		if err != nil {
			return "", err
		}
		var list struct {
			Blocks []struct {
				ID    string `json:"block_id"`
				Label string `json:"label"`
			} `json:"blocks"`
		}
		if err := json.Unmarshal(out, &list); err != nil {
			return "", fmt.Errorf("rex block ls: %w", err)
		}
		for _, b := range list.Blocks {
			if b.Label != label {
				continue
			}
			out, err := rex("block", "call", "-s", session.ID, "-b", b.ID, "process")
			if err != nil {
				return "", err
			}
			var now struct {
				Child *struct{} `json:"child"`
			}
			if err := json.Unmarshal(out, &now); err != nil {
				return "", fmt.Errorf("rex block call: %w", err)
			}
			if now.Child != nil {
				return b.ID, nil
			}
			if _, err := rex("block", "close", "-s", session.ID, b.ID); err != nil {
				return "", err
			}
		}
	}
	return "", nil
}

func startCommand(r *repo, args []string, out io.Writer) error {
	work := strings.TrimSpace(strings.Join(args, " "))
	if work == "" {
		return errors.New(`usage: factory start <issue, file of a plan, or "what you want">`)
	}
	here, err := os.Getwd()
	if err != nil {
		return err
	}
	tab, err := start(r, here, work)
	if err != nil {
		return err
	}
	if tab.already {
		fmt.Fprintf(out, "already open: %s %s\n", tab.label, tab.block)
		return nil
	}
	fmt.Fprintf(out, "started: %s %s\n", tab.label, tab.block)
	return nil
}

func rexConfig() (string, error) {
	if path := os.Getenv("REX_CONFIG"); path != "" {
		return path, nil
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "rex", "init.lua"), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".config", "rex", "init.lua"), err
}

var loadsFactory = regexp.MustCompile(`(?m)^[^\n-]*require\s*\(?\s*["']factory["']`)

// installRex adds the factory's actions to Rex's configuration. When Rex
// refuses the result, everything is as it was.
func installRex(out io.Writer) error {
	config, err := rexConfig()
	if err != nil {
		return err
	}
	before, err := os.ReadFile(config)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	after := before
	if !loadsFactory.Match(before) {
		if len(before) > 0 && !bytes.HasSuffix(before, []byte("\n")) {
			after = append(bytes.Clone(before), '\n')
		}
		after = append(bytes.Clone(after), strings.TrimPrefix(rexKeys, map[bool]string{true: "\n"}[len(before) == 0])...)
	}
	module := filepath.Join(filepath.Dir(config), "factory.lua")
	old, oldErr := os.ReadFile(module)
	if oldErr == nil && !bytes.HasPrefix(old, []byte("-- Written by `factory rex`")) {
		return fmt.Errorf("%s is not the factory's; move it first", module)
	}
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		return err
	}
	undo := func(path string, data []byte, had bool) error {
		if had {
			return os.WriteFile(path, data, 0o644)
		}
		return os.Remove(path)
	}
	hadConfig := err == nil
	if err := os.WriteFile(module, rexActions, 0o644); err != nil {
		return err
	}
	if !bytes.Equal(before, after) {
		if err := os.WriteFile(config, after, 0o644); err != nil {
			return errors.Join(err, undo(module, old, oldErr == nil))
		}
	}
	if _, err := rex("config", "check", config); err != nil {
		failed := fmt.Errorf("Rex refused the configuration, so nothing changed: %w", err)
		if !bytes.Equal(before, after) {
			failed = errors.Join(failed, undo(config, before, hadConfig))
		}
		return errors.Join(failed, undo(module, old, oldErr == nil))
	}
	fmt.Fprintln(out, "wrote:", module)
	if !bytes.Equal(before, after) {
		fmt.Fprintln(out, "keys:", config)
	}
	if _, err := rex("config", "reload"); err != nil {
		fmt.Fprintln(out, "now run: rex config reload")
	}
	return nil
}
