package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// watch passes the output and the exit code through, so it can wrap any check.
func watch(r *repo, command []string, out io.Writer) error {
	var patterns []*regexp.Regexp
	for _, p := range r.cfg.FailurePatterns {
		re, err := regexp.Compile("(?m)" + p)
		if err != nil || re.NumSubexp() < 1 {
			return fmt.Errorf("failure_patterns: %q needs to be a valid pattern with one group", p)
		}
		patterns = append(patterns, re)
	}
	var seen bytes.Buffer
	cmd := exec.Command(command[0], command[1:]...)
	both := io.MultiWriter(out, &seen)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, both, both
	err := cmd.Run()
	var failed *exec.ExitError
	if !errors.As(err, &failed) {
		return err
	}
	var names []string
	for _, re := range patterns {
		for _, m := range re.FindAllStringSubmatch(seen.String(), -1) {
			names = append(names, m[1])
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if len(names) == 0 {
		names = []string{"unrecognized"}
	}
	sha, _ := git(".", "rev-parse", "--short", "HEAD")
	tail := seen.String()
	tail = tail[max(0, len(tail)-4000):]
	for _, name := range names {
		if err := r.record(event{Kind: "failure", Signature: name, Branch: r.branch(), Commit: sha, Output: tail}); err != nil {
			return err
		}
	}
	return exit(max(1, failed.ExitCode()))
}

type pullRequest struct {
	Number  int       `json:"number"`
	State   string    `json:"state"`
	Draft   bool      `json:"isDraft"`
	Head    string    `json:"headRefName"`
	Base    string    `json:"baseRefName"`
	Created time.Time `json:"createdAt"`
	Merged  time.Time `json:"mergedAt"`
	Commits []struct {
		At time.Time `json:"committedDate"`
	} `json:"commits"`
}

// pullRequests is empty when there is no GitHub to ask: the local triggers
// still work.
func pullRequests(r *repo) []pullRequest {
	cmd := exec.Command("gh", "pr", "list", "--state", "all", "--limit", "40", "--json", "number,state,headRefName,createdAt,mergedAt,commits")
	cmd.Dir = r.root
	data, err := cmd.Output()
	if err != nil {
		return nil
	}
	var prs []pullRequest
	if json.Unmarshal(data, &prs) != nil {
		return nil
	}
	return prs
}

type reason struct {
	Job string `json:"job"` // correct or reflect
	Why string `json:"why"`
}

func decide(cfg config, log []event, prs []pullRequest) []reason {
	last := map[string]time.Time{}
	for _, e := range log {
		if e.Kind == "ran" && e.At.After(last[e.Job]) {
			last[e.Job] = e.At
		}
	}
	due := []reason{}

	type places struct{ branches, commits map[string]bool }
	failures := map[string]places{}
	var order []string
	for _, e := range log {
		if e.Kind != "failure" || e.Signature == "unrecognized" || !e.At.After(last["correct"]) || strings.HasPrefix(e.Branch, branchPrefix) {
			continue
		}
		p, ok := failures[e.Signature]
		if !ok {
			p = places{map[string]bool{}, map[string]bool{}}
			failures[e.Signature] = p
			order = append(order, e.Signature)
		}
		p.branches[e.Branch], p.commits[e.Commit] = true, true
	}
	for _, name := range order {
		p := failures[name]
		// Branches still on one commit share one bug; that is not a repetition.
		if min(len(p.branches), len(p.commits)) >= cfg.SameFailure {
			due = append(due, reason{"correct", fmt.Sprintf("%s failed on %d branches", name, len(p.branches))})
		}
	}

	for _, e := range log {
		for _, job := range []string{"correct", "reflect"} {
			if e.Kind == "milestone" && e.At.After(last[job]) {
				due = append(due, reason{job, "milestone delivered: " + e.Name})
			}
		}
	}

	merged := 0
	for _, pr := range prs {
		if strings.HasPrefix(pr.Head, branchPrefix) {
			continue
		}
		if !pr.Merged.IsZero() && pr.Merged.After(last["correct"]) {
			merged++
		}
		late := 0
		for _, c := range pr.Commits {
			if c.At.After(pr.Created) && c.At.After(last["reflect"]) {
				late++
			}
		}
		if late >= cfg.LateCommits {
			due = append(due, reason{"reflect", fmt.Sprintf("pull request %d took %d commits after it was opened", pr.Number, late)})
		}
	}
	if merged >= cfg.MergedPRs {
		due = append(due, reason{"correct", fmt.Sprintf("%d pull requests merged since the last run", merged)})
	}
	return due
}

// prove runs command on the base with the new test, then on HEAD. A check
// nobody has seen fail proves nothing.
func prove(ctx context.Context, r *repo, tests, command []string, out io.Writer) error {
	if dirty, err := git(r.root, "status", "--porcelain", "--untracked-files=no"); err != nil {
		return err
	} else if dirty != "" {
		return errors.New("commit the change first; prove compares commits")
	}
	head, err := git(r.root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	base, err := git(r.root, "merge-base", r.cfg.Base, "HEAD")
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "factory-prove-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	passes := func(name, ref string, overlay bool) (bool, error) {
		tree := filepath.Join(tmp, name)
		if _, err := git(r.root, "worktree", "add", "-q", "--detach", tree, ref); err != nil {
			return false, err
		}
		defer git(r.root, "worktree", "remove", "--force", tree)
		if overlay {
			if _, err := git(tree, append([]string{"checkout", head, "--"}, tests...)...); err != nil {
				return false, err
			}
		}
		cmd := exec.CommandContext(ctx, command[0], command[1:]...)
		cmd.Dir = tree
		ownGroup(cmd)
		data, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			return false, errors.New("interrupted")
		}
		var failed *exec.ExitError
		if err != nil && !errors.As(err, &failed) {
			return false, err // the command never ran
		}
		tail := lines(string(data))
		tail = tail[max(0, len(tail)-12):]
		fmt.Fprintf(out, "== %s %.12s: exit %d\n%s\n\n", name, ref, cmd.ProcessState.ExitCode(), strings.Join(tail, "\n"))
		return err == nil, nil
	}
	onBase, err := passes("base", base, true)
	if err != nil {
		return err
	}
	onHead, err := passes("head", head, false)
	if err != nil {
		return err
	}
	switch {
	case onBase:
		return errors.New("NOT proven. It also passes without the change")
	case !onHead:
		return errors.New("NOT proven. It fails with the change")
	}
	fmt.Fprintln(out, "factory: proven. It fails without the change and passes with it.")
	fmt.Fprintln(out, "factory: read the base output above: it must fail for the reason you claim.")
	return nil
}

// ownGroup makes a cancelled command take the processes it started with it.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

// waiting lists the improvements that nobody has reviewed yet. A squash merge
// leaves the branch unmerged as far as git knows, so the pull request decides.
func waiting(r *repo, prs []pullRequest) ([]string, error) {
	out, err := git(r.root, "branch", "--list", branchPrefix+"*", "--no-merged", r.cfg.Base, "--format=%(refname:short)")
	if err != nil {
		return nil, err
	}
	names := lines(out)
	for _, pr := range prs {
		switch {
		case !strings.HasPrefix(pr.Head, branchPrefix):
		case pr.State != "OPEN":
			names = slices.DeleteFunc(names, func(n string) bool { return n == pr.Head })
		case !slices.Contains(names, pr.Head):
			names = append(names, pr.Head)
		}
	}
	return names, nil
}

// clearWorktree removes the last run's worktree unless it is the only place
// that holds some work.
func clearWorktree(r *repo, tree string) error {
	if _, err := git(r.root, "worktree", "prune"); err != nil {
		return err
	}
	if _, err := os.Stat(tree); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if dirty, err := git(tree, "status", "--porcelain"); err != nil {
		return err
	} else if dirty != "" {
		return fmt.Errorf("%s holds uncommitted work from a run that was killed; commit it or discard it first", tree)
	}
	refs, err := git(tree, "for-each-ref", "--contains", "HEAD", "refs/heads", "refs/remotes")
	if err != nil {
		return err
	}
	if refs == "" {
		return fmt.Errorf("%s has commits that are on no branch; keep them on one first", tree)
	}
	_, err = git(r.root, "worktree", "remove", tree)
	return err
}

func run(ctx context.Context, r *repo, dry bool, out io.Writer) error {
	if err := os.MkdirAll(r.store(""), 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(r.store("lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("another run is in progress")
	}
	// Closing is not enough: a process the agent left behind may hold it too.
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

	log, err := r.signals()
	if err != nil {
		return err
	}
	prs := pullRequests(r)
	due := decide(r.cfg, log, prs)
	if len(due) == 0 {
		fmt.Fprintln(out, "factory: nothing is due")
		return nil
	}
	if remote, _, ok := strings.Cut(r.cfg.Base, "/"); ok && !dry {
		if _, err := git(r.root, "fetch", "-q", remote); err != nil {
			fmt.Fprintln(out, "factory: going on without the latest base:", err)
		}
	}
	if _, err := git(r.root, "rev-parse", "--verify", "-q", r.cfg.Base+"^{commit}"); err != nil {
		return fmt.Errorf("the base %q in %s does not exist here", r.cfg.Base, configPath)
	}
	// Next to the repository: agents refuse to write inside a .git directory.
	tree := filepath.Dir(r.gitDir) + "-factory"
	names, err := waiting(r, prs)
	if err != nil {
		return err
	}
	if len(names) > 0 {
		fmt.Fprintln(out, "factory: due, but an improvement still waits for review:", strings.Join(names, ", "))
		fmt.Fprintln(out, "factory: merge or close its pull request. To drop it: git worktree remove "+tree+" && git branch -D <branch>")
		return nil
	}

	skill, err := skills.ReadFile("skills/factory/references/improve.md")
	if err != nil {
		return err
	}
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "%s\n\n## This run\n\nDue now:\n", strings.TrimSpace(string(skill)))
	for _, d := range due {
		fmt.Fprintf(out, "due: %s: %s\n", d.Job, d.Why)
		fmt.Fprintf(&prompt, "- %s: %s\n", d.Job, d.Why)
	}
	fmt.Fprintf(&prompt, "\nEvents: %s\n", r.store("events.jsonl"))
	if r.cfg.Check != "" {
		fmt.Fprintf(&prompt, "The repository's check: %s\n", r.cfg.Check)
	}
	if dry {
		fmt.Fprintf(out, "\n%s", prompt.String())
		return nil
	}

	start := time.Now()
	name := branchPrefix + start.Format("20060102-150405.000")
	if err := clearWorktree(r, tree); err != nil {
		return err
	}
	if _, err := git(r.root, "worktree", "add", "-q", "-b", name, tree, r.cfg.Base); err != nil {
		return err
	}
	args := slices.Clone(r.cfg.Agent)
	for i := range args {
		args[i] = strings.ReplaceAll(args[i], "{prompt}", prompt.String())
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(r.cfg.AgentMinutes)*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = tree, out, out
	ownGroup(cmd)
	// The agent holds the lock too: if this process is killed, no second agent
	// starts while the first still works.
	cmd.ExtraFiles = []*os.File{lock}
	agentErr := cmd.Run()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // servers it forgot, which hold the lock
	}

	if dirty, err := git(tree, "status", "--porcelain"); err != nil {
		return err
	} else if dirty != "" { // some sandboxes cannot commit; do not lose the work
		if _, err := git(tree, "add", "-A"); err != nil {
			return err
		}
		if _, err := git(tree, "commit", "-q", "--no-verify", "-m", "Work the agent left uncommitted"); err != nil {
			return err
		}
	}
	// The agent may have left the branch; bring its commits back to it.
	if _, err := git(tree, "merge-base", "--is-ancestor", name, "HEAD"); err != nil {
		return fmt.Errorf("the agent moved away from %s; its work is in %s", name, tree)
	}
	if on, _ := git(tree, "branch", "--show-current"); on != name {
		if _, err := git(tree, "switch", "-q", "-C", name); err != nil {
			return err
		}
	}
	commits, err := git(r.root, "rev-list", "--count", r.cfg.Base+".."+name)
	if err != nil {
		return err
	}
	if commits == "0" {
		_, a := git(r.root, "worktree", "remove", "--force", tree)
		_, b := git(r.root, "branch", "-D", name)
		if err := errors.Join(a, b); err != nil {
			return err
		}
		fmt.Fprintln(out, "factory: the agent changed nothing")
	} else {
		fmt.Fprintf(out, "factory: %s commits on %s, in %s. Nothing was pushed.\n", commits, name, tree)
	}
	if agentErr != nil {
		return fmt.Errorf("the agent failed, so this stays due: %w", agentErr)
	}
	jobs := map[string]bool{}
	for _, d := range due {
		if !jobs[d.Job] {
			jobs[d.Job] = true
			if err := r.record(event{At: start, Kind: "ran", Job: d.Job, Branch: name}); err != nil {
				return err
			}
		}
	}
	return nil
}

func featureMap(r *repo, out io.Writer) error {
	if len(r.cfg.Surfaces) == 0 {
		return errors.New(`set "surfaces" in ` + configPath + " first")
	}
	files, err := git(r.root, "-c", "core.quotePath=false", "ls-files", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	mapFiles, err := glob(r.cfg.FeatureMap)
	if err != nil {
		return err
	}
	var text strings.Builder
	for _, f := range lines(files) {
		if mapFiles.MatchString(f) {
			data, err := os.ReadFile(filepath.Join(r.root, f))
			if err != nil && !errors.Is(err, fs.ErrNotExist) { // deleted, not committed
				return err
			}
			text.Write(data)
		}
	}
	total, missing := 0, 0
	for _, s := range r.cfg.Surfaces {
		in, err := glob(s.Files)
		if err != nil {
			return err
		}
		re, err := regexp.Compile("(?m)" + s.Pattern)
		if err != nil || re.NumSubexp() < 1 {
			return fmt.Errorf("surfaces: %q needs to be a valid pattern with one group", s.Pattern)
		}
		for _, f := range lines(files) {
			if !in.MatchString(f) {
				continue
			}
			data, err := os.ReadFile(filepath.Join(r.root, f))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			for _, m := range re.FindAllSubmatchIndex(data, -1) {
				if m[2] < 0 {
					continue // group 1 took no part in this match
				}
				total++
				name := string(data[m[2]:m[3]])
				if !mentions(text.String(), name) {
					missing++
					fmt.Fprintf(out, "%s:%d %s\n", f, 1+bytes.Count(data[:m[0]], []byte("\n")), name)
				}
			}
		}
	}
	if total == 0 {
		return errors.New("the surface patterns match nothing; fix them")
	}
	fmt.Fprintf(out, "factory: %d of %d surfaces are in the feature map\n", total-missing, total)
	if missing > 0 {
		return exit(1)
	}
	return nil
}

// mentions says whether name stands alone in text: /wallets is not mentioned
// by /wallets/{id}.
func mentions(text, name string) bool {
	part := func(b byte) bool {
		return b == '/' || b == '-' || b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	}
	for from := 0; ; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(name)
		if (start == 0 || !part(text[start-1])) && (end == len(text) || !part(text[end])) {
			return true
		}
		from = start + 1
	}
}

func glob(pattern string) (*regexp.Regexp, error) {
	q := regexp.QuoteMeta(pattern)
	q = strings.ReplaceAll(q, `\*\*/`, `(?:.*/)?`)
	q = strings.ReplaceAll(q, `\*\*`, `.*`)
	q = strings.ReplaceAll(q, `\*`, `[^/]*`)
	return regexp.Compile("^" + q + "$")
}
