package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const configPath = ".factory/config.json"

// branchPrefix marks the factory's own work, which never triggers more of it.
const branchPrefix = "factory/"

type surface struct {
	// Files is a glob from the repository root; ** crosses directories.
	Files string `json:"files"`
	// Pattern finds one surface; group 1 is what the feature map must mention.
	Pattern string `json:"pattern"`
}

type config struct {
	Base              string    `json:"base"`
	Check             string    `json:"check"`
	ProtectedBranches []string  `json:"protected_branches"`
	FailurePatterns   []string  `json:"failure_patterns"`
	SameFailure       int       `json:"same_failure_branches"`
	MergedPRs         int       `json:"merged_prs"`
	LateCommits       int       `json:"commits_after_pr_opened"`
	Agent             []string  `json:"agent"`
	AgentMinutes      int       `json:"agent_timeout_minutes"`
	FeatureMap        string    `json:"feature_map"`
	Surfaces          []surface `json:"surfaces"`
	Tracker           tracker   `json:"tracker"`
	// GitHooks is the folder of the repository's own git hooks, if it has one.
	GitHooks string `json:"git_hooks,omitempty"`
	// Shots is the command that walks the journeys and keeps their pictures.
	Shots string `json:"shots,omitempty"`
	// Session is the agent that factory start opens, with {name} and {work}.
	Session []string `json:"session,omitempty"`
}

func (c config) session() []string {
	if len(c.Session) > 0 {
		return c.Session
	}
	return []string{"claude", "--worktree", "{name}", "/factory {work}"}
}

func defaults() config {
	return config{
		Base:              "origin/main",
		ProtectedBranches: []string{"main", "master"},
		FailurePatterns:   []string{`^\s*--- FAIL: (\S+)`, `^FAIL: (\S+)`, `\(SQLSTATE (\w+)\)`},
		SameFailure:       2,
		MergedPRs:         10,
		LateCommits:       4,
		Agent:             []string{"claude", "-p", "{prompt}", "--permission-mode", "auto", "--max-budget-usd", "10"},
		AgentMinutes:      60,
		FeatureMap:        ".*/skills/verify-*/features/*.md",
		Surfaces:          []surface{},
	}
}

type repo struct {
	root   string
	gitDir string // shared by every worktree
	cfg    config
	watch  []string // files the inventory is read from
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func openRepo(dir string) (*repo, error) {
	root, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, errors.New("not inside a git repository")
	}
	gitDir, err := git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	r := &repo{root: root, gitDir: gitDir, cfg: defaults()}
	data, err := os.ReadFile(filepath.Join(root, configPath))
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r.cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", configPath, err)
	}
	if err := r.cfg.Tracker.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", configPath, err)
	}
	return r, nil
}

type event struct {
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"` // failure, milestone or ran
	Name      string    `json:"name,omitempty"`
	Job       string    `json:"job,omitempty"`
	Signature string    `json:"signature,omitempty"`
	Branch    string    `json:"branch,omitempty"`
	Commit    string    `json:"commit,omitempty"`
	Output    string    `json:"output,omitempty"`
}

func (r *repo) store(name string) string { return filepath.Join(r.gitDir, "factory", name) }

func (r *repo) record(e event) error {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.store(""), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(r.store("events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	return errors.Join(err, f.Close())
}

func (r *repo) events() ([]event, error) {
	f, err := os.Open(r.store("events.jsonl"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var log []event
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 1<<20)
	for scan.Scan() {
		var e event
		if err := json.Unmarshal(scan.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name(), err)
		}
		log = append(log, e)
	}
	return log, scan.Err()
}

// signals are the events. It first records, once each, the milestones the
// tracker shows as finished.
func (r *repo) signals() ([]event, error) {
	log, err := r.events()
	if err != nil || r.cfg.Tracker.Kind != "markdown" {
		return log, err
	}
	b, err := openBoard(r)
	if err != nil {
		return nil, err
	}
	for _, name := range b.milestones() {
		if !delivered(log, name) {
			e := event{At: time.Now(), Kind: "milestone", Name: name}
			if err := r.record(e); err != nil {
				return nil, err
			}
			log = append(log, e)
		}
	}
	return log, nil
}

func delivered(log []event, name string) bool {
	return slices.ContainsFunc(log, func(e event) bool { return e.Kind == "milestone" && e.Name == name })
}

func (r *repo) branch() string {
	if name, err := git(".", "branch", "--show-current"); err == nil && name != "" {
		return name
	}
	sha, _ := git(".", "rev-parse", "--short", "HEAD")
	return sha
}
