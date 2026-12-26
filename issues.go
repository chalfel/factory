package main

import (
	"bytes"
	"cmp"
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
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// tracker is where the Linear Method's issues, projects and cycles live.
type tracker struct {
	Kind string `json:"kind"` // linear, markdown, or empty for none
	Team string `json:"team,omitempty"`
	// The rest is for markdown.
	Dir        string `json:"dir,omitempty"`
	Prefix     string `json:"prefix,omitempty"`
	CycleStart string `json:"cycle_start,omitempty"` // first day of cycle 1
	CycleWeeks int    `json:"cycle_weeks,omitempty"`
}

func (t tracker) validate() error {
	switch t.Kind {
	case "":
		return nil
	case "linear":
		if t.Team == "" {
			return errors.New(`tracker: linear needs "team", the team's key`)
		}
		return nil
	case "markdown":
	default:
		return fmt.Errorf("tracker: kind %q is not linear or markdown", t.Kind)
	}
	if !filepath.IsLocal(t.Dir) {
		return errors.New(`tracker: "dir" must be a folder inside the repository`)
	}
	if !regexp.MustCompile(`^[A-Z][A-Z0-9]*$`).MatchString(t.Prefix) {
		return errors.New(`tracker: "prefix" must be capital letters, as in KD`)
	}
	if _, err := time.Parse(time.DateOnly, t.CycleStart); err != nil {
		return errors.New(`tracker: "cycle_start" must be a date, as in 2026-01-05`)
	}
	if t.CycleWeeks < 1 {
		return errors.New(`tracker: "cycle_weeks" must be 1 or more`)
	}
	return nil
}

// cycle is the number of the cycle that now falls in; 0 is before the first.
func (t tracker) cycle(now time.Time) int {
	start, _ := time.Parse(time.DateOnly, t.CycleStart)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if today.Before(start) {
		return 0
	}
	return int(today.Sub(start).Hours()/24)/(7*t.CycleWeeks) + 1
}

// The statuses a person decides, then the ones the pull requests decide.
// done is in both: a design or a decision finishes without a pull request.
const (
	triage     = "triage"
	backlog    = "backlog"
	todo       = "todo"
	canceled   = "canceled"
	done       = "done"
	inProgress = "in progress"
	inReview   = "in review"
)

var (
	written    = []string{triage, backlog, todo, canceled, done}
	priorities = []string{"urgent", "high", "medium", "low", ""}
	issueKeys  = []string{"status", "priority", "owner", "project", "milestone", "cycle", "blocked_by", "parent"}
)

type document struct {
	file string // from the repository root
	meta map[string]string
	text string
}

func (d document) list(key string) []string {
	return strings.FieldsFunc(strings.Trim(d.meta[key], "[]"), func(r rune) bool { return strings.ContainsRune(`, "'`, r) })
}

type issue struct {
	document
	id     string
	title  string
	status string // what is true now, not only what the file says
	branch string
	subs   []*issue
}

type board struct {
	cfg      tracker
	now      int
	issues   []*issue
	byID     map[string]*issue
	projects map[string]document
	designs  map[string]document // each has its project's name
	aims     map[string]document // initiatives
	problems []string
	offline  bool // no GitHub to ask: only files and branches count
}

func readDocument(root, file string) (document, error) {
	data, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		return document{file: file, meta: map[string]string{}}, err
	}
	return parseDocument(file, data)
}

func parseDocument(file string, data []byte) (document, error) {
	d := document{file: file, meta: map[string]string{}}
	text := strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n")
	head, body, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n")
	if !strings.HasPrefix(text, "---\n") || !ok {
		return d, errors.New("starts without a --- header")
	}
	for _, line := range lines(head) {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return d, fmt.Errorf("header line %q is not key: value", line)
		}
		if _, twice := d.meta[key]; twice {
			return d, fmt.Errorf("header repeats %q", key)
		}
		d.meta[key] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
	d.text = body
	return d, nil
}

// parsePlan reads a plan or a design. Only a design may have no header.
func parsePlan(folder, file string, data []byte) (document, error) {
	if folder == "designs" && !bytes.HasPrefix(data, []byte("---")) {
		return document{file: file, meta: map[string]string{}, text: string(data)}, nil
	}
	return parseDocument(file, data)
}

func (d document) unknownKeys(known ...string) (unknown []string) {
	for key := range d.meta {
		if !slices.Contains(known, key) {
			unknown = append(unknown, key)
		}
	}
	slices.Sort(unknown)
	return unknown
}

func (d document) heading() string {
	for _, line := range lines(d.text) {
		if title, ok := strings.CutPrefix(line, "# "); ok {
			return strings.TrimSpace(title)
		}
	}
	return ""
}

func openBoard(r *repo) (*board, error) { return readBoard(r, r.everyPull) }

// readBoard reads the files, and asks for the pull requests once they are fine.
func readBoard(r *repo, everyPull func() ([]pullRequest, error)) (*board, error) {
	t := r.cfg.Tracker
	if t.Kind != "markdown" {
		return nil, fmt.Errorf("the tracker in %s is %q; factory issues reads only markdown", configPath, t.Kind)
	}
	b := &board{cfg: t, now: t.cycle(time.Now()), byID: map[string]*issue{}}
	bad := func(file, format string, args ...any) {
		b.problems = append(b.problems, file+": "+fmt.Sprintf(format, args...))
	}
	folder := func(name string) (map[string]document, error) {
		docs := map[string]document{}
		entries, err := os.ReadDir(filepath.Join(r.root, t.Dir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, e := range entries {
			key, ok := strings.CutSuffix(e.Name(), ".md")
			if !ok {
				continue
			}
			file := filepath.Join(t.Dir, name, e.Name())
			d := document{file: file}
			data, err := os.ReadFile(filepath.Join(r.root, file))
			if err == nil {
				d, err = parsePlan(name, file, data)
			}
			if err != nil {
				bad(d.file, "%v", err)
				continue
			}
			docs[key] = d
		}
		return docs, nil
	}
	var err error
	if b.aims, err = folder("initiatives"); err != nil {
		return nil, err
	}
	if b.projects, err = folder("projects"); err != nil {
		return nil, err
	}
	if b.designs, err = folder("designs"); err != nil {
		return nil, err
	}
	files, err := folder("issues")
	if err != nil {
		return nil, err
	}
	name := regexp.MustCompile(`^(` + t.Prefix + `-[1-9]\d*)(-.*)?$`)
	for key, d := range files {
		m := name.FindStringSubmatch(key)
		if m == nil {
			bad(d.file, "the name must start with %s-<number>", t.Prefix)
			continue
		}
		i := &issue{document: d, id: m[1], title: d.heading()}
		if other := b.byID[i.id]; other != nil {
			bad(max(d.file, other.file), "%s is also %s", i.id, min(d.file, other.file))
			continue
		}
		b.byID[i.id] = i
		b.issues = append(b.issues, i)
	}
	slices.SortFunc(b.issues, func(x, y *issue) int { return cmp.Compare(number(x.id), number(y.id)) })
	for _, i := range b.issues {
		if up := b.byID[i.meta["parent"]]; up != nil {
			up.subs = append(up.subs, i)
		}
	}
	b.settle(r, everyPull)
	return b, nil
}

func number(id string) int {
	n, _ := strconv.Atoi(id[strings.LastIndex(id, "-")+1:])
	return n
}

// everyPull is every pull request, open or not, with what a status needs.
func (r *repo) everyPull() ([]pullRequest, error) {
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, "gh", "pr", "list", "--state", "all", "--limit", "1000", "--json", "number,state,isDraft,headRefName,baseRefName,mergedAt")
	cmd.Dir = r.root
	var prs []pullRequest
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return prs, json.Unmarshal(data, &prs)
}

// settle gives every issue the status its pull requests and branches show.
func (b *board) settle(r *repo, everyPull func() ([]pullRequest, error)) {
	prs, err := everyPull()
	b.offline = err != nil
	refs, _ := git(r.root, "for-each-ref", "--format=%(refname:lstrip=2)", "refs/heads", "refs/remotes")

	for _, i := range b.issues {
		i.status = i.meta["status"]
		if i.status == done || i.status == canceled {
			continue
		}
		named := regexp.MustCompile(`(?i)(^|[^a-z0-9])` + i.id + `($|[^a-z0-9])`)
		var mine []pullRequest
		for _, pr := range prs {
			if named.MatchString(pr.Head) {
				mine = append(mine, pr)
			}
		}
		// The first that applies: ready for review, draft, merged.
		for _, pr := range mine {
			if pr.State == "OPEN" && (i.branch == "" || i.status == inProgress && !pr.Draft) {
				i.status, i.branch = inReview, pr.Head
				if pr.Draft {
					i.status = inProgress
				}
			}
		}
		for _, pr := range mine {
			if i.branch == "" && pr.State == "MERGED" {
				i.status, i.branch = landed(pr, prs, r.cfg.Base)
			}
		}
		if i.branch != "" || i.status == done {
			continue
		}
		for _, ref := range lines(refs) {
			// The branch of a closed pull request is dropped work.
			if named.MatchString(ref) && !slices.ContainsFunc(mine, func(pr pullRequest) bool { return onBranch(ref, pr.Head) }) {
				i.status, i.branch = inProgress, ref
				break
			}
		}
	}
	seen := map[*issue]bool{}
	for _, i := range b.issues {
		i.fromSubs(seen)
	}
}

// onBranch says if ref, perhaps with its remote in front, is branch.
func onBranch(ref, branch string) bool {
	return ref == branch || strings.HasSuffix(ref, "/"+branch)
}

// landed follows a merged pull request down its stack. Merged into a branch
// that is itself in review, the work is in review there and not in the trunk.
func landed(pr pullRequest, prs []pullRequest, trunk string) (status, branch string) {
	for range len(prs) {
		if onBranch(trunk, pr.Base) {
			return done, ""
		}
		n := slices.IndexFunc(prs, func(p pullRequest) bool {
			return p.Head == pr.Base && (p.State == "OPEN" || p.State == "MERGED" && !p.Merged.Before(pr.Merged))
		})
		if n < 0 {
			break
		}
		if prs[n].State == "OPEN" {
			return inReview, prs[n].Head
		}
		pr = prs[n]
	}
	return inProgress, pr.Base
}

// fromSubs finishes an issue when its sub-issues are finished.
func (i *issue) fromSubs(seen map[*issue]bool) {
	if seen[i] {
		return
	}
	seen[i] = true
	finished, started := 0, false
	for _, s := range i.subs {
		s.fromSubs(seen)
		switch s.status {
		case done, canceled:
			finished++
			started = started || s.status == done
		case inProgress, inReview:
			started = true
		}
	}
	if len(i.subs) == 0 || i.branch != "" || i.status == done || i.status == canceled {
		return
	}
	if finished == len(i.subs) && started {
		i.status = done
	} else if started {
		i.status = inProgress
	}
}

// cycle is where the issue is now: what one cycle leaves, the next one takes.
func (b *board) cycle(i *issue) int {
	n, _ := strconv.Atoi(i.meta["cycle"])
	if n > 0 && n < b.now && i.status != done && i.status != canceled {
		return b.now
	}
	return n
}

// milestones names the finished ones. A project without any is one itself.
func (b *board) milestones() (names []string) {
	type progress struct{ done, open int }
	all := map[string]*progress{}
	staged := map[string]bool{}
	for _, i := range b.issues {
		project, stage := i.meta["project"], i.meta["milestone"]
		if project == "" || i.status == canceled {
			continue
		}
		name := project
		if stage != "" {
			name += " / " + stage
			staged[project] = true
		}
		if all[name] == nil {
			all[name] = &progress{}
		}
		if i.status == done {
			all[name].done++
		} else {
			all[name].open++
		}
	}
	for name, p := range all {
		if p.done > 0 && p.open == 0 && !staged[name] {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// rank puts a priority nobody defined last.
func rank(i *issue) int {
	if n := slices.Index(priorities, i.meta["priority"]); n >= 0 {
		return n
	}
	return len(priorities)
}

func (i *issue) hasWork() bool {
	return !slices.ContainsFunc(i.subs, func(s *issue) bool { return s.status != canceled })
}

// next is the most important issue that can start now. An issue whose blocker
// is only waiting for the merge can start too, stacked on it. With an owner,
// only that person's issues count: nobody takes work that is someone else's.
func (b *board) next(owner string) (*issue, []*issue) {
	var best *issue
	var under []*issue
	for _, i := range b.issues {
		c := b.cycle(i)
		if up := b.byID[i.meta["parent"]]; up != nil && up.status == canceled {
			continue
		}
		if i.status != todo || !i.hasWork() || c < 1 || c > b.now {
			continue
		}
		if owner != "" && i.meta["owner"] != owner {
			continue
		}
		var on []*issue
		ready := true
		for _, id := range i.list("blocked_by") {
			blocker := b.byID[id]
			switch {
			case blocker == nil:
				ready = false
			case blocker.status == inReview:
				on = append(on, blocker)
			case blocker.status != done && blocker.status != canceled:
				ready = false
			}
		}
		if ready && (best == nil || rank(i) < rank(best)) {
			best, under = i, on
		}
	}
	return best, under
}

var userStory = regexp.MustCompile(`(?i)^(as an? .+\bi (want|need|can|would)\b|como (um|uma) .+\b(quero|preciso|gostaria)\b)`)

// check lists what breaks the format or the method.
func (b *board) check() []string {
	bad := func(d document, format string, args ...any) {
		b.problems = append(b.problems, d.file+": "+fmt.Sprintf(format, args...))
	}
	for _, d := range b.aims {
		for _, k := range d.unknownKeys("owner", "target", "status") {
			bad(d, "unknown key %q", k)
		}
		if d.meta["owner"] == "" {
			bad(d, "an initiative needs one owner")
		}
	}
	for _, d := range b.projects {
		for _, k := range d.unknownKeys("initiative", "lead", "members", "start", "target", "milestones", "status") {
			bad(d, "unknown key %q", k)
		}
		if _, ok := b.aims[d.meta["initiative"]]; !ok {
			bad(d, "a project serves an initiative; %q is not one", d.meta["initiative"])
		}
		if len(d.list("lead")) != 1 {
			bad(d, "a project needs exactly one lead")
		}
		if n := len(d.list("members")); n > 3 {
			bad(d, "%d members; the method keeps a project to 1-3 people", n)
		}
		for _, h := range []string{"Why", "What", "How"} {
			if !regexp.MustCompile(`(?m)^## ` + h + `\s*$`).MatchString(d.text) {
				bad(d, "the spec has no ## %s", h)
			}
		}
		start, err1 := time.Parse(time.DateOnly, d.meta["start"])
		target, err2 := time.Parse(time.DateOnly, d.meta["target"])
		switch {
		case err1 != nil || err2 != nil:
			bad(d, "start and target must be dates")
		case target.Before(start):
			bad(d, "the target is before the start")
		case target.Sub(start) > 21*24*time.Hour && d.meta["milestones"] == "":
			bad(d, "longer than 3 weeks: scope it down, or break it into milestones")
		}
	}
	for name, d := range b.designs {
		if _, ok := b.projects[name]; !ok {
			bad(d, "a design has the name of its project; %q is not one", name)
		}
	}
	for _, i := range b.issues {
		for _, k := range i.unknownKeys(issueKeys...) {
			bad(i.document, "unknown key %q", k)
		}
		if !slices.Contains(written, i.meta["status"]) {
			bad(i.document, "status %q is not one of %s; pull requests decide the others", i.meta["status"], strings.Join(written, ", "))
		}
		if !slices.Contains(priorities, i.meta["priority"]) {
			bad(i.document, "priority %q is not urgent, high, medium or low", i.meta["priority"])
		}
		if i.title == "" {
			bad(i.document, "no # title")
		}
		if userStory.MatchString(i.title) {
			bad(i.document, "the title is a user story; say what the task is")
		}
		if n := len(strings.Fields(i.meta["owner"])); n > 1 || strings.Contains(i.meta["owner"], ",") {
			bad(i.document, "an issue has one owner")
		} else if n == 0 && !slices.Contains([]string{triage, backlog, canceled}, i.status) {
			bad(i.document, "it is %s and has no owner", i.status)
		}
		if c := i.meta["cycle"]; c != "" {
			if n, err := strconv.Atoi(c); err != nil || n < 1 {
				bad(i.document, "cycle %q is not a cycle number", c)
			} else if i.status == triage || i.status == backlog {
				bad(i.document, "it is in cycle %s but still in %s", c, i.status)
			}
		}
		if p := i.meta["project"]; p != "" {
			d, ok := b.projects[p]
			if !ok {
				bad(i.document, "no project %q", p)
			} else if m := i.meta["milestone"]; m != "" && !slices.Contains(d.list("milestones"), m) {
				bad(i.document, "project %q has no milestone %q", p, m)
			}
		} else if i.meta["milestone"] != "" {
			bad(i.document, "a milestone needs its project")
		}
		for _, id := range append(i.list("blocked_by"), i.list("parent")...) {
			if b.byID[id] == nil {
				bad(i.document, "no issue %s", id)
			}
		}
		for _, key := range []string{"blocked_by", "parent"} {
			if b.loops(i, key) {
				bad(i.document, "%s leads back to %s", key, i.id)
			}
		}
	}
	slices.Sort(b.problems)
	return b.problems
}

func (b *board) loops(from *issue, key string) bool {
	seen := map[string]bool{}
	queue := from.list(key)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if id == from.id {
			return true
		}
		if i := b.byID[id]; i != nil && !seen[id] {
			seen[id] = true
			queue = append(queue, i.list(key)...)
		}
	}
	return false
}

// newIssue writes the file for one more issue. The number is unique across
// the worktrees of this clone, and past every issue git has seen.
func newIssue(r *repo, args []string, out io.Writer) error {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" || strings.HasPrefix(args[0], "-") {
		return errors.New(`usage: factory issues new "<title>" [key=value]...`)
	}
	title := strings.Join(strings.Fields(args[0]), " ")
	meta := map[string]string{"status": triage}
	for _, a := range args[1:] {
		key, value, ok := strings.Cut(a, "=")
		if !ok || !slices.Contains(issueKeys, key) || strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("%q is not key=value with a key from: %s", a, strings.Join(issueKeys, ", "))
		}
		meta[key] = value
	}
	t := r.cfg.Tracker
	if err := os.MkdirAll(r.store(""), 0o755); err != nil {
		return err
	}
	counter, err := os.OpenFile(r.store("last-issue"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer counter.Close()
	if err := syscall.Flock(int(counter.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	data, err := io.ReadAll(counter)
	if err != nil {
		return err
	}
	last, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	dir := filepath.Join(t.Dir, "issues")
	known, err := git(r.root, "log", "--all", "--format=", "--name-only", "--", dir)
	if err != nil {
		known = "" // no commit yet
	}
	here, err := filepath.Glob(filepath.Join(r.root, dir, "*.md"))
	if err != nil {
		return err
	}
	id := regexp.MustCompile(`^` + t.Prefix + `-(\d+)`)
	for _, f := range append(lines(known), here...) {
		if m := id.FindStringSubmatch(filepath.Base(f)); m != nil {
			n, _ := strconv.Atoi(m[1])
			last = max(last, n)
		}
	}
	last++

	var b strings.Builder
	b.WriteString("---\n")
	for _, key := range issueKeys {
		if key == "status" || key == "priority" || key == "owner" || meta[key] != "" {
			b.WriteString(strings.TrimSpace(key+": "+meta[key]) + "\n")
		}
	}
	b.WriteString("---\n# " + title + "\n")
	slug := strings.Join(strings.FieldsFunc(strings.ToLower(title), func(c rune) bool {
		return !unicode.IsLetter(c) && !unicode.IsDigit(c)
	}), "-")
	if cut := []rune(slug); len(cut) > 50 {
		slug = strings.Trim(string(cut[:50]), "-")
	}
	file := filepath.Join(dir, strings.TrimSuffix(fmt.Sprintf("%s-%d-%s", t.Prefix, last, slug), "-")+".md")
	if err := os.MkdirAll(filepath.Join(r.root, dir), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(r.root, file), []byte(b.String()), 0o644); err != nil {
		return err
	}
	if err := counter.Truncate(0); err != nil {
		return err
	}
	if _, err := counter.WriteAt([]byte(strconv.Itoa(last)), 0); err != nil {
		return err
	}
	fmt.Fprintln(out, file)
	return nil
}

func issues(r *repo, args []string, out io.Writer) error {
	b, err := openBoard(r)
	if err != nil {
		return err
	}
	command := ""
	if len(args) > 0 {
		command = args[0]
	}
	if b.offline && command != "new" && command != "check" {
		fmt.Fprintln(out, "factory: GitHub did not answer; an issue counts as done only if its file says so")
	}
	if len(b.problems) > 0 && command != "new" && command != "check" {
		fmt.Fprintf(out, "factory: %d files could not be read; see factory issues check\n", len(b.problems))
	}
	switch command {
	case "new":
		return newIssue(r, args[1:], out)
	case "check":
		problems := b.check()
		for _, p := range problems {
			fmt.Fprintln(out, p)
		}
		if len(problems) > 0 {
			return exit(1)
		}
		fmt.Fprintf(out, "%d issues, %d projects, %d initiatives: ok\n", len(b.issues), len(b.projects), len(b.aims))
		return nil
	case "next":
		owner := ""
		if len(args) > 1 {
			owner = args[1]
		}
		i, under := b.next(owner)
		if i == nil && owner != "" {
			fmt.Fprintf(out, "nothing of %s in cycle %d can start\n", owner, b.now)
			return nil
		}
		if i == nil {
			fmt.Fprintf(out, "nothing in cycle %d can start\n", b.now)
			return nil
		}
		fmt.Fprintf(out, "%s %s\nfile: %s\n", i.id, i.title, i.file)
		for _, u := range under {
			fmt.Fprintf(out, "builds on: %s, in review on %s\n", u.id, u.branch)
		}
		return nil
	case "", "--all":
	default:
		return fmt.Errorf("unknown: factory issues %s; see factory help", command)
	}

	fmt.Fprintf(out, "cycle %d\n", b.now)
	order := []string{inReview, inProgress, todo, triage, backlog, done, canceled}
	shown := slices.Clone(b.issues)
	slices.SortStableFunc(shown, func(x, y *issue) int {
		return cmp.Or(
			cmp.Compare(slices.Index(order, x.status), slices.Index(order, y.status)),
			cmp.Compare(rank(x), rank(y)))
	})
	for _, i := range shown {
		if command == "" && (i.status == done || i.status == canceled) {
			continue
		}
		where := ""
		if c := b.cycle(i); c > 0 {
			where = fmt.Sprintf("cycle %d", c)
		}
		fmt.Fprintf(out, "%-8s %-11s %-7s %-8s %s\n", i.id, i.status, cmp.Or(i.meta["priority"], "-"), cmp.Or(where, "-"), i.title)
	}
	return nil
}
