package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// openPull is an open pull request, with what the screen shows of it.
type openPull struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	URL       string `json:"url"`
	Draft     bool   `json:"isDraft"`
	Fork      bool   `json:"isCrossRepository"`
	Head      string `json:"headRefName"`
	Commit    string `json:"headRefOid"`
	Base      string `json:"baseRefName"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Review    string `json:"reviewDecision"`
	Author    struct {
		Login string `json:"login"`
	} `json:"author"`
	Files []struct {
		Path      string `json:"path"`
		Deletions int    `json:"deletions"`
	} `json:"files"`
	Checks []check `json:"statusCheckRollup"`

	unknownChecks bool // the token may not read them
}

// check is a check run, or a commit status, which has only Context and State.
type check struct {
	Name       string `json:"name"`
	Context    string `json:"context"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

const (
	passed  = "passed"
	failed  = "failed"
	running = "running"
)

func (c check) title() string {
	if c.Name != "" {
		return c.Name
	}
	return c.Context
}

func (c check) result() string {
	word := c.Conclusion
	if c.Context != "" {
		word = c.State
	}
	switch word {
	case "SUCCESS", "NEUTRAL", "SKIPPED":
		return passed
	case "", "PENDING", "EXPECTED":
		return running
	}
	return failed
}

// checks sums them up; empty when there are none, or none that can be read.
func (p openPull) checks() string {
	sum := ""
	for _, c := range p.Checks {
		switch c.result() {
		case failed:
			return failed
		case running:
			sum = running
		case passed:
			if sum == "" {
				sum = passed
			}
		}
	}
	return sum
}

// yours says if the pull request waits for a person and nothing else.
func (p openPull) yours() bool {
	return !p.Draft && p.Review != "APPROVED" && p.Review != "CHANGES_REQUESTED" && p.checks() != failed && p.checks() != running
}

// plan is a project, its design or an initiative: in this checkout, or proposed by an
// open pull request, which has no text until it is read from GitHub.
type plan struct {
	document
	key      string
	kind     string // project, design or initiative
	pull     *openPull
	accepted bool // the trunk has it
}

func (p plan) title() string {
	if t := p.heading(); t != "" {
		return t
	}
	return p.key
}

// gh runs in the repository's folder, so it finds the host and the account.
func (r *repo) gh(args ...string) ([]byte, error) {
	ctx, stop := context.WithTimeout(context.Background(), time.Minute)
	defer stop()
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = r.root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	switch {
	case err == nil:
		return out, nil
	case ctx.Err() != nil:
		return nil, errors.New("GitHub took more than a minute to answer")
	case errors.Is(err, exec.ErrNotFound):
		return nil, errors.New("gh is not installed; see https://cli.github.com")
	}
	text := strings.TrimSpace(stderr.String())
	if text == "" {
		text = err.Error()
	}
	return nil, errors.New(oneLine(text))
}

func openPulls(r *repo) ([]*openPull, error) {
	const fields = "number,title,body,url,isDraft,isCrossRepository,headRefName,headRefOid,baseRefName,additions,deletions,reviewDecision,author,files"
	list := func(fields string) ([]byte, error) {
		return r.gh("pr", "list", "--state", "open", "--limit", "100", "--json", fields)
	}
	data, err := list(fields + ",statusCheckRollup")
	blind := false
	if err != nil {
		// Some tokens read pull requests but not checks.
		if data, blind = nil, true; strings.Contains(err.Error(), "not accessible") {
			data, err = list(fields)
		}
	}
	if err != nil {
		return nil, err
	}
	var prs []*openPull
	if err := json.Unmarshal(data, &prs); err != nil {
		return nil, fmt.Errorf("gh pr list: %w", err)
	}
	for _, p := range prs {
		p.unknownChecks = blind
	}
	return prs, nil
}

// mark changes when the tracker's files, the config or a branch do. It only
// looks, so it can run every few seconds.
func (r *repo) mark() string {
	h := fnv.New64a()
	refs, _ := git(r.root, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads", "refs/remotes")
	io.WriteString(h, refs+r.shotsMark())
	see := func(file string, info fs.FileInfo) {
		fmt.Fprintf(h, "\n%s %d %d", file, info.Size(), info.ModTime().UnixNano())
	}
	if info, err := os.Stat(filepath.Join(r.root, configPath)); err == nil {
		see(configPath, info)
	}
	if r.cfg.Tracker.Kind == "markdown" {
		filepath.WalkDir(filepath.Join(r.root, r.cfg.Tracker.Dir), func(file string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				if info, err := e.Info(); err == nil {
					see(file, info)
				}
			}
			return nil // what can't be read is reported by the reading itself
		})
	}
	// A folder's time changes when a file comes or goes.
	seen := map[string]bool{".": true}
	for _, f := range r.watch {
		for ; !seen[f]; f = path.Dir(f) {
			seen[f] = true
			if info, err := os.Stat(filepath.Join(r.root, f)); err == nil {
				see(f, info)
			}
		}
	}
	return fmt.Sprint(h.Sum64())
}

// inventoryInputs finds the files to read, and leaves them to be watched.
func inventoryInputs(r *repo) (*tree, *inventoryConfig, error) {
	r.watch = []string{inventoryPath}
	t, err := checkout(r)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := readInventoryConfig(t)
	if cfg != nil {
		r.watch = cfg.inputs(t)
	}
	return t, cfg, err
}

// pullsChanged asks GitHub if a pull request changed since the answer that had
// this etag. A no costs nothing of the hourly limit.
func (r *repo) pullsChanged(etag string) (now string, changed bool, err error) {
	args := []string{"api", "-i", "repos/{owner}/{repo}/pulls?state=all&sort=updated&direction=desc&per_page=1"}
	if etag != "" {
		args = append(args, "-H", "If-None-Match: "+etag)
	}
	out, err := r.gh(args...)
	if err != nil {
		if etag != "" && strings.Contains(err.Error(), "HTTP 304") {
			return etag, false, nil
		}
		return "", false, err
	}
	for _, l := range lines(string(out)) {
		key, value, _ := strings.Cut(l, ":")
		if strings.EqualFold(key, "etag") {
			return strings.TrimSpace(value), true, nil
		}
	}
	return "", false, errors.New("GitHub gave no etag")
}

func pullWalks(r *repo, p *openPull) ([]walk, error) {
	base, err := pullBase(r, p)
	if err != nil {
		return nil, err
	}
	return readWalks(r, base, p.Commit)
}

func pullDiff(r *repo, p *openPull) (string, error) {
	out, err := r.gh("pr", "diff", fmt.Sprint(p.Number), "--color", "never")
	return string(out), err
}

// api calls the repository the pull request is in, on its own host.
func (r *repo) api(p *openPull, rest string, args ...string) ([]byte, error) {
	u, err := url.Parse(p.URL)
	if err != nil {
		return nil, err
	}
	name, _, ok := strings.Cut(strings.Trim(u.Path, "/"), "/pull/")
	if !ok {
		return nil, fmt.Errorf("%q is not a pull request's address", p.URL)
	}
	return r.gh(append([]string{"api", "--hostname", u.Host, "repos/" + name + rest}, args...)...)
}

// proposedText reads a plan from the pull request that proposes it.
func proposedText(r *repo, p plan) (document, error) {
	parts := strings.Split(p.file, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	data, err := r.api(p.pull, "/contents/"+strings.Join(parts, "/")+"?ref="+p.pull.Commit, "-H", "Accept: application/vnd.github.raw+json")
	if err != nil {
		return document{}, err
	}
	return parsePlan(path.Base(path.Dir(p.file)), p.file, data)
}

// approve approves the commit that was on the screen, and no other.
func approve(r *repo, p *openPull) error {
	data, err := r.api(p, fmt.Sprintf("/pulls/%d", p.Number))
	if err != nil {
		return err
	}
	var now struct {
		State string `json:"state"`
		Head  struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.Unmarshal(data, &now); err != nil {
		return err
	}
	if now.State != "open" || now.Head.SHA != p.Commit {
		return fmt.Errorf("#%d changed since you read it; review it again", p.Number)
	}
	_, err = r.api(p, fmt.Sprintf("/pulls/%d/reviews", p.Number), "--method", "POST", "-f", "event=APPROVE", "-f", "commit_id="+p.Commit)
	return err
}

// plans lists the proposals first: they are what waits for a decision.
func plans(r *repo, b *board, prs []*openPull) []plan {
	var proposed, here []plan
	trunk, err := git(r.root, "ls-tree", "-rz", "--name-only", r.cfg.Base, "--", b.cfg.Dir)
	known := err == nil
	inTrunk := strings.Split(trunk, "\x00")

	for _, k := range []struct {
		kind, folder string
		docs         map[string]document
	}{{"project", "projects", b.projects}, {"initiative", "initiatives", b.aims}, {"design", "designs", b.designs}} {
		folder := path.Join(filepath.ToSlash(b.cfg.Dir), k.folder)
		for _, p := range prs {
			for _, f := range p.Files {
				key, ok := strings.CutSuffix(path.Base(f.Path), ".md")
				// In the trunk already, it is an update and not a proposal.
				if !ok || path.Dir(f.Path) != folder || slices.Contains(inTrunk, f.Path) {
					continue
				}
				proposed = append(proposed, plan{document: document{file: f.Path}, key: key, kind: k.kind, pull: p})
			}
		}
		var names []string
		for name := range k.docs {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			d := k.docs[name]
			file := filepath.ToSlash(d.file)
			if slices.ContainsFunc(proposed, func(p plan) bool { return p.file == file }) {
				continue
			}
			here = append(here, plan{document: d, key: name, kind: k.kind, accepted: !known || slices.Contains(inTrunk, file)})
		}
	}
	return append(proposed, here...)
}

// projectOf is the project a pull request works for, or "".
func (d *loaded) projectOf(p *openPull) string {
	for _, x := range d.plans {
		if x.pull == p && x.kind != "initiative" {
			return x.key
		}
	}
	if d.board != nil {
		for _, i := range d.board.issues {
			if i.meta["project"] != "" && pullOf(i, []*openPull{p}) != nil {
				return i.meta["project"]
			}
		}
	}
	return ""
}

// issuesOf are the project's, in the order of the numbers.
func (b *board) issuesOf(project string) (list []*issue) {
	for _, i := range b.issues {
		if i.meta["project"] == project && i.status != canceled {
			list = append(list, i)
		}
	}
	return list
}

// pullOf is the open pull request that does the issue's work.
func pullOf(i *issue, prs []*openPull) *openPull {
	named := regexp.MustCompile(`(?i)(^|[^a-z0-9])` + i.id + `($|[^a-z0-9])`)
	var draft *openPull
	for _, p := range prs {
		if !named.MatchString(p.Head) {
			continue
		}
		if !p.Draft {
			return p
		}
		if draft == nil {
			draft = p
		}
	}
	return draft
}

type stacked struct {
	*openPull
	depth int
}

// stacks puts each pull request under the one it is built on. A base that two
// branches could be, or a circle, leaves the pull request on its own.
func stacks(prs []*openPull) (rows []stacked) {
	heads := map[string][]*openPull{}
	for _, p := range prs {
		if !p.Fork {
			heads[p.Head] = append(heads[p.Head], p)
		}
	}
	on := map[*openPull][]*openPull{}
	var roots []*openPull
	for _, p := range prs {
		if below := heads[p.Base]; len(below) == 1 && below[0] != p {
			on[below[0]] = append(on[below[0]], p)
		} else {
			roots = append(roots, p)
		}
	}
	seen := map[*openPull]bool{}
	var add func(p *openPull, depth int)
	add = func(p *openPull, depth int) {
		if seen[p] {
			return
		}
		seen[p] = true
		rows = append(rows, stacked{p, depth})
		for _, next := range on[p] {
			add(next, depth+1)
		}
	}
	for _, p := range append(roots, prs...) {
		add(p, 0)
	}
	return rows
}

// clean drops what could move the cursor or recolor the terminal: titles,
// descriptions and diffs come from other people.
func clean(s string) string {
	return strings.Map(func(c rune) rune {
		if c == '\n' || c == '\t' {
			return c
		}
		if unicode.IsControl(c) || unicode.Is(unicode.Bidi_Control, c) {
			return -1
		}
		return c
	}, s)
}

func oneLine(s string) string { return strings.Join(strings.Fields(clean(s)), " ") }
