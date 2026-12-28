package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const uiPulls = `[
 {"number":9,"title":"Plan recurring","headRefName":"plan/recurring","headRefOid":"c9","baseRefName":"main","state":"OPEN","url":"https://github.com/acme/kido/pull/9","files":[{"path":"plan/projects/recurring.md"}]},
 {"number":8,"title":"Join the fees","headRefName":"feat/kd-2","headRefOid":"c8","baseRefName":"feat/kd-1","state":"OPEN","isDraft":true,"url":"https://github.com/acme/kido/pull/8"},
 {"number":7,"title":"Export \u001b[2Jas CSV","headRefName":"feat/kd-1","headRefOid":"c7","baseRefName":"main","state":"OPEN","url":"https://github.com/acme/kido/pull/7","body":"## What changes\nA file."}]`

// newUI opens the screen on a project, with a gh that logs what it is asked.
// head is the commit GitHub says #7 is at.
func newUI(t *testing.T, head string) (*screen, sandbox) {
	t.Helper()
	s := makeSandbox(t, boardConfig(time.Now().AddDate(0, 0, -15)))
	s.write("plan/projects/statements.md", "---\nlead: ana\n---\n# Statements\n## Why\nForty lines.\n")
	s.write("plan/designs/statements.md", "# Statements\nOne file a day.\n")
	s.issue(1, "status: todo\nowner: ana\nproject: statements")
	s.issue(2, "status: todo\nowner: rui\nproject: statements\nblocked_by: [KD-1]")
	s.issue(3, "status: done\nproject: statements")
	s.commit()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(s.bin, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("pulls", uiPulls)
	write("gh", `#!/bin/sh
echo "$*" >> "`+s.bin+`/log"
case "$*" in
"pr list"*) cat "`+s.bin+`/pulls" ;;
"pr diff"*) printf 'diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-old line\n+new line\ndiff --git a/y.go b/y.go\n@@ -1 +1 @@\n--- a dash comment\n' ;;
*contents*) printf -- '---\nlead: rui\n---\n# Recurring billing\nSeven asked.\n' ;;
*/reviews*) echo '{}' ;;
*pulls/7) echo '{"state":"open","head":{"sha":"`+head+`"}}' ;;
esac
`)
	t.Setenv("PATH", s.bin+":/usr/bin:/bin")
	u, err := newScreen([]string{s.dir, s.dir})
	if err != nil {
		t.Fatal(err)
	}
	u.Update(tea.WindowSizeMsg{Width: 140, Height: 60})
	follow(u, u.load(u.project(), false))
	return u, s
}

// follow runs what a key started, to its end.
func follow(u *screen, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			follow(u, c)
		}
	case nil, spinMsg:
	default:
		_, next := u.Update(msg)
		follow(u, next)
	}
}

func press(u *screen, keys ...string) {
	for _, k := range keys {
		follow(u, u.press(k))
	}
}

func shows(t *testing.T, u *screen, want ...string) {
	t.Helper()
	out := ansi.Strip(u.render())
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Fatalf("the screen lacks %q:\n%s", w, out)
		}
	}
}

func asked(t *testing.T, s sandbox) string {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(s.bin, "log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(log)
}

func TestUIPages(t *testing.T) {
	u, s := newUI(t, "c7")
	if len(u.projects) != 1 {
		t.Fatalf("the same folder twice is %d projects", len(u.projects))
	}
	shows(t, u, "Plan 2", "Design 1", "Tasks 2", "PR 3", "Recurring billing", "Seven asked.", "1 of 3 done")
	if !strings.Contains(asked(t, s), "repos/acme/kido/contents/plan/projects/recurring.md?ref=c9") {
		t.Error("the proposal was not read at its own commit")
	}
	press(u, "down")
	shows(t, u, "Forty lines.", "lead        ana", "KD-2")
	press(u, "right")
	shows(t, u, "One file a day.")
	press(u, "right")
	shows(t, u, "In review 1", "In progress 1", "Done 1")
	press(u, "p") // the pull request of KD-1
	shows(t, u, "What changes", "feat/kd-1 → main", "└ #8")
	if strings.Contains(u.render(), "\x1b[2J") {
		t.Error("a title reached the terminal with its escape codes")
	}
	press(u, "enter")
	shows(t, u, "x.go", "-old line", "+new line", "--- a dash comment")
}

func TestUIStaysWithTheProject(t *testing.T) {
	u, s := newUI(t, "c7")
	s.write("plan/projects/apples.md", "---\nlead: ana\n---\n# Apples\n")
	s.write("plan/designs/apples.md", "# Apples\n")
	s.issue(4, "status: triage")
	follow(u, u.load(u.project(), true))
	press(u, "end")
	for _, want := range []string{"plan/designs/statements.md", "KD-1", "#7"} {
		press(u, "right")
		if it := u.item(); it.key != want || it.project != "statements" {
			t.Fatalf("page %s is at %s of %q, want %s", tabs[u.tab], it.key, it.project, want)
		}
	}
	// A page without the project does not lose it.
	press(u, "left", "left", "left", "up", "up")
	if it := u.item(); it.project != "recurring" {
		t.Fatalf("at %s", it.key)
	}
	press(u, "right", "right", "right")
	if it := u.item(); it.key != "#9" {
		t.Fatalf("lost the project on the way: at %s", it.key)
	}
}

func TestUIApprovesOnlyWhatWasRead(t *testing.T) {
	u, s := newUI(t, "c7")
	press(u, "left", "left", "down", "a")
	shows(t, u, "Approve #7 at c7")
	press(u, "n")
	if strings.Contains(asked(t, s), "reviews") {
		t.Fatal("approved without a yes")
	}
	press(u, "a", "y")
	shows(t, u, "Approved #7")
	if !strings.Contains(asked(t, s), "repos/acme/kido/pulls/7/reviews --method POST -f event=APPROVE -f commit_id=c7") {
		t.Fatalf("no approval of c7:\n%s", asked(t, s))
	}
	press(u, "down", "a") // #8 is a draft
	shows(t, u, "A draft can't be approved yet")
}

func TestUIRefusesAMovedPullRequest(t *testing.T) {
	u, s := newUI(t, "newer")
	press(u, "left", "left", "down", "a", "y")
	shows(t, u, "Not approved: #7 changed since you read it")
	if strings.Contains(asked(t, s), "reviews") {
		t.Fatal("approved a commit nobody read")
	}
}

func TestUIRefreshKeepsTheReadersPlace(t *testing.T) {
	u, s := newUI(t, "c7")
	press(u, "left", "left", "down", "enter")
	replace := func(text string) {
		if err := os.WriteFile(filepath.Join(s.bin, "pulls"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		follow(u, u.load(u.project(), false)) // as the timer does
	}
	replace(strings.Replace(uiPulls, "[", `[{"number":10,"headRefName":"z","baseRefName":"main","state":"OPEN"},`, 1))
	if it := u.item(); it.key != "#7" || !u.reading {
		t.Fatalf("a new pull request moved the reader to %s", it.key)
	}
	press(u, "a")
	replace(`[]`)
	if u.reading || u.asking != nil {
		t.Fatal("still reading a pull request that is gone")
	}
	shows(t, u, "No open pull requests")
}

func TestUISaysWhatFailed(t *testing.T) {
	u, s := newUI(t, "c7")
	if err := os.Remove(filepath.Join(s.bin, "gh")); err != nil {
		t.Fatal(err)
	}
	press(u, "left", "left", "r")
	shows(t, u, "gh is not installed", "pull requests unknown")
	press(u, "right", "right")
	shows(t, u, "GitHub did not answer", "Statements")
}

// addInventory gives the project an inventory, and #7 a commit that changes it.
func addInventory(u *screen, s sandbox) {
	s.write(inventoryPath, `{"dir":"docs/inventory","sources":[{"kind":"job","files":"jobs","pattern":"^(\\w+)$"}]}`)
	s.write("jobs", "bill\nremind\n")
	s.write("docs/inventory/money.md", "# Money\n\n## journey Pay\n\nA long walk. Uses the job.\n\nUses: `job bill`, `external Stripe`\n\n## job bill\n\nCharges by `external Stripe`.\n\n## external Stripe\n\nCards.\n")
	s.commit()
	base := s.git("rev-parse", "HEAD")
	s.write("jobs", "bill\nremind\nrefund\n")
	s.commit()
	head := s.git("rev-parse", "HEAD")
	s.git("init", "-q", "--bare", "../origin")
	s.git("remote", "add", "origin", "../origin")
	s.git("push", "-q", "origin", base+":refs/heads/main", head+":refs/pull/7/head")
	s.git("reset", "-q", "--hard", base)
	pulls := strings.Replace(uiPulls, `"headRefOid":"c7"`, `"headRefOid":"`+head+`"`, 1)
	if err := os.WriteFile(filepath.Join(s.bin, "pulls"), []byte(pulls), 0o644); err != nil {
		s.t.Fatal(err)
	}
	gh, err := os.ReadFile(filepath.Join(s.bin, "gh"))
	if err != nil {
		s.t.Fatal(err)
	}
	more := `case "$*" in *compare/main...*) echo '{"merge_base_commit":{"sha":"` + base + `"}}'; exit;; esac` + "\n"
	text := strings.Replace(string(gh), "case ", more+"case ", 1)
	if err := os.WriteFile(filepath.Join(s.bin, "gh"), []byte(text), 0o755); err != nil {
		s.t.Fatal(err)
	}
	follow(u, u.load(u.project(), false))
}

func TestUIInventory(t *testing.T) {
	u, s := newUI(t, "c7")
	press(u, "left")
	shows(t, u, "No inventory yet")
	addInventory(u, s)
	at := func(want string) {
		t.Helper()
		if it := u.item(); it == nil || it.key != want {
			t.Fatalf("at %+v, want %s", it, want)
		}
	}
	at("journey Pay")
	shows(t, u, "Inventory 4", "Money", "A long walk", "Uses 2", "1 problem here")
	if out := ansi.Strip(u.render()); strings.Contains(out, "Uses: ") {
		t.Error("the links are there twice")
	}
	press(u, "n", "enter")
	at("job bill")
	shows(t, u, "Used by 1", "Charges by external Stripe", "jobs:1")
	press(u, "N", "enter")
	at("external Stripe")
	shows(t, u, "Used by 2")
	press(u, "esc", "esc")
	at("journey Pay")
	press(u, "/", "r", "e", "m")
	at("job remind")
	shows(t, u, "No explanation yet", "/rem")
	press(u, "z")
	shows(t, u, `Nothing here has "remz"`)
	press(u, "backspace", "enter", "q")
	at("job remind")
	press(u, "esc")
	shows(t, u, "journey 1")

	press(u, "left", "home", "down")
	at("#7")
	shows(t, u, "Inventory 1", "+ job refund")
	if s.git("for-each-ref", "refs/heads", "refs/remotes", "--format=%(refname)") != "refs/heads/main\nrefs/remotes/origin/main" {
		t.Error("reading a pull request moved branches: " + s.git("for-each-ref"))
	}

	p := u.project()
	s.write("jobs", "bill\n")
	u.Update(hereMsg{p, p.r.mark()})
	if !p.loading {
		t.Error("the code changed and the inventory was not read again")
	}
}

func TestUIFitsEveryWindow(t *testing.T) {
	u, s := newUI(t, "c7")
	addInventory(u, s)
	for _, w := range []int{1, 31, 32, 40, 48, 60, 95, 96, 103, 104, 200} {
		for _, h := range []int{1, 7, 8, 19, 20, 24, 25, 60} {
			u.Update(tea.WindowSizeMsg{Width: w, Height: h})
			for tab := range tabs {
				u.tab = tab
				for _, reading := range []bool{false, true} {
					u.open(reading)
					rows := strings.Split(u.render(), "\n")
					if w < smallest || h < lowest {
						continue
					}
					if len(rows) != h {
						t.Fatalf("%dx%d, page %d: %d lines", w, h, tab, len(rows))
					}
					for _, r := range rows {
						if got := ansi.StringWidth(r); got != w {
							t.Fatalf("%dx%d, page %d: a line of %d: %q", w, h, tab, got, ansi.Strip(r))
						}
					}
				}
			}
		}
	}
}

func TestUIAdaptsToTheWindow(t *testing.T) {
	u, s := newUI(t, "c7")
	addInventory(u, s)
	size := func(w, h int) { u.Update(tea.WindowSizeMsg{Width: w, Height: h}) }
	press(u, "left")
	for _, c := range []struct {
		w, h        int
		has, hasNot string
	}{
		{140, 40, "Plan 2   Design 1", "‹"},
		{70, 40, "A long walk", "│"}, // under the list
		{70, 20, "! remind", "walk"}, // the list alone
		{48, 40, "Plan   Design   Tasks   PR   Inventory 4", "Plan 2"},
		{34, 12, "‹ Inventory 4 ›", "Design"},
	} {
		size(c.w, c.h)
		out := ansi.Strip(u.render())
		if !strings.Contains(out, c.has) || strings.Contains(out, c.hasNot) || !strings.Contains(out, "q quit") {
			t.Errorf("%dx%d should have %q and not %q:\n%s", c.w, c.h, c.has, c.hasNot, out)
		}
	}
	// A narrower window has more lines of the same text.
	var body strings.Builder
	for i := range 80 {
		body.WriteString("Sentence " + strings.Repeat("x", i%9) + " is long enough to need more than one line in a narrow window.\n\n")
	}
	size(140, 40)
	u.item().thing.text, u.drawnKey = body.String()+"HERE\n\n"+body.String(), ""
	press(u, "enter")
	for i, l := range u.detail() {
		if strings.Contains(l, "HERE") {
			u.scroll = 0
			u.scrollBy(i - u.room()/2)
		}
	}
	for _, w := range []int{60, 40, 140} {
		size(w, 40)
		shows(t, u, "HERE")
	}
}

func TestUISeesWhatChangedHere(t *testing.T) {
	u, s := newUI(t, "c7")
	p := u.project()
	look := func() tea.Cmd {
		_, cmd := u.Update(hereMsg{p, p.r.mark()})
		return cmd
	}
	before := asked(t, s)
	look()
	if p.loading {
		t.Fatal("reads again when nothing changed")
	}
	for name, change := range map[string]func(){
		"a file":   func() { s.issue(4, "status: todo\nproject: statements") },
		"a branch": func() { s.git("branch", "feat/kd-4") },
	} {
		change()
		look()
		if !p.loading {
			t.Fatalf("%s changed and nothing was read", name)
		}
		p.loading = false
		follow(u, u.load(p, true))
	}
	press(u, "right", "right")
	shows(t, u, "In progress 2", "KD-4")
	if asked(t, s) != before {
		t.Error("asked GitHub about a change in this clone")
	}
}

func TestUISeesWhatChangedOnGitHub(t *testing.T) {
	u, s := newUI(t, "c7")
	p := u.project()
	gh := `#!/bin/sh
case "$*" in
*'If-None-Match: "one"'*) echo "gh: HTTP 304" >&2; exit 1 ;;
*) printf 'HTTP/2.0 200 OK\r\nEtag: "one"\r\n\r\n[]' ;;
esac
`
	if err := os.WriteFile(filepath.Join(s.bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	ask := func() bool {
		etag, changed, err := p.r.pullsChanged(p.etag)
		u.Update(thereMsg{p, etag, changed, err})
		return p.loading
	}
	if ask() || p.etag != `"one"` {
		t.Fatalf("the first answer is only where to start; etag %q", p.etag)
	}
	if ask() {
		t.Fatal("reads again when nothing changed")
	}
	p.etag = `"zero"`
	if !ask() {
		t.Fatal("a pull request changed and nothing was read")
	}
	// Another change, while the first is still being read.
	p.etag = `"zero"`
	ask()
	u.Update(loadedMsg{p, p.data})
	if !p.loading || p.stale {
		t.Fatal("a change during a load was lost")
	}
}

func TestUIReadsRunningChecksMoreOften(t *testing.T) {
	u, _ := newUI(t, "c7")
	p, now := u.project(), time.Now()
	p.data.at = now.Add(-readRunning)
	if u.due(p, now) {
		t.Error("due with no check running")
	}
	p.data.prs[0].Checks = []check{{Name: "t", Status: "IN_PROGRESS"}}
	if !u.due(p, now) {
		t.Error("not due while a check runs")
	}
}

func TestUINeedsATerminal(t *testing.T) {
	newSandbox(t, `{}`).want("factory ui", 1, "needs a terminal")
}

func TestStacks(t *testing.T) {
	pr := func(n int, head, base string) *openPull { return &openPull{Number: n, Head: head, Base: base} }
	fork := pr(5, "a", "main")
	fork.Fork = true
	twin := pr(7, "t", "main")
	for name, c := range map[string]struct {
		prs   []*openPull
		order []int
		depth []int
	}{
		"a stack":                 {[]*openPull{pr(3, "c", "b"), pr(2, "b", "a"), pr(1, "a", "main")}, []int{1, 2, 3}, []int{0, 1, 2}},
		"a circle":                {[]*openPull{pr(1, "a", "b"), pr(2, "b", "a")}, []int{1, 2}, []int{0, 1}},
		"a fork is no base":       {[]*openPull{fork, pr(6, "x", "a")}, []int{5, 6}, []int{0, 0}},
		"two bases with one name": {[]*openPull{twin, pr(8, "t", "dev"), pr(9, "y", "t")}, []int{7, 8, 9}, []int{0, 0, 0}},
	} {
		var order, depth []int
		for _, r := range stacks(c.prs) {
			order, depth = append(order, r.Number), append(depth, r.depth)
		}
		if !slices.Equal(order, c.order) || !slices.Equal(depth, c.depth) {
			t.Errorf("%s: %v at %v", name, order, depth)
		}
	}
}

func TestChecksSumUp(t *testing.T) {
	run := func(c string) check { return check{Name: "t", Conclusion: c} }
	status := func(c string) check { return check{Context: "ci", State: c} }
	for want, list := range map[string][]check{
		"":      nil,
		passed:  {run("SUCCESS"), run("SKIPPED"), status("SUCCESS")},
		running: {run("SUCCESS"), run(""), status("PENDING")},
		failed:  {run(""), run("TIMED_OUT"), run("SUCCESS")},
	} {
		if got := (openPull{Checks: list}).checks(); got != want {
			t.Errorf("%v is %q, want %q", list, got, want)
		}
	}
}

func TestATokenWithoutChecksStillLists(t *testing.T) {
	_, s := newUI(t, "c7")
	gh := `#!/bin/sh
case "$*" in *statusCheckRollup*) echo "Resource not accessible by personal access token" >&2; exit 1;; esac
cat "` + s.bin + `/pulls"
`
	if err := os.WriteFile(filepath.Join(s.bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := openRepo(s.dir)
	prs, err2 := openPulls(r)
	if err := errors.Join(err, err2); err != nil || len(prs) != 3 || !prs[0].unknownChecks {
		t.Fatalf("%d pull requests, %v", len(prs), err)
	}
}

func TestUIAgents(t *testing.T) {
	u, s := newUI(t, "c7")
	said := func(state, label, more string) string {
		return `{"block":"block:` + label[len(label)-1:] + `","label":"` + label + `","records":[{"state":"` + state + `"` + more + `}]}` + "\n"
	}
	put := func(answer string) {
		t.Helper()
		script := "#!/bin/sh\nshift\necho \"$*\" >> '" + s.bin + "/rexlog'\ncase \"$1\" in do) cat <<'EOF'\n" + answer + "EOF\n;; esac\n"
		if err := os.WriteFile(filepath.Join(s.bin, "rex"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	look := func() {
		t.Helper()
		list, err := readAgents()
		if err != nil {
			t.Fatal(err)
		}
		u.Update(agentsMsg{list, nil})
	}
	t.Setenv("REX_BIN_DIR", s.bin)
	t.Setenv("REX_BLOCK", "block:0")
	put(said("working", "repo KD-1", "") +
		said("blocked", "repo sharing", `,"msg":"approve Bash: \u001b[2Jls"`) +
		said("blocked", "other KD-9", "") +
		`{"block":"block:x","label":"repo old","ended":true}` + "\n" +
		`{"block":"block:y","label":"repo parent","records":[{"state":"working"},{"id":"a","state":"done"},{"id":"b","state":"blocked","msg":"a child"}]}` + "\n")
	look()
	press(u, "right", "right", "home")
	shows(t, u, "Agents 3", "sharing", "waits for you", "approve Bash", "working · ana", "s its tab", "Tasks 5")
	if out := ansi.Strip(u.render()); strings.Contains(out, "KD-9") {
		t.Errorf("shows an agent of another project:\n%s", out)
	}
	if n := u.agentsWaiting(u.project()); n != 2 {
		t.Errorf("%d wait for a person, want 2: a waiting child counts", n)
	}
	press(u, "s")
	shows(t, u, "Went to repo sharing")
	if log, _ := os.ReadFile(filepath.Join(s.bin, "rexlog")); !strings.Contains(string(log), "block focus block:g") {
		t.Errorf("did not go to the tab:\n%s", log)
	}

	// An answer that fails keeps what was known; one without agents does not.
	u.Update(agentsMsg{nil, errors.New("restarting")})
	shows(t, u, "Agents 3")
	put("")
	look()
	if out := ansi.Strip(u.render()); strings.Contains(out, "Agents") {
		t.Errorf("keeps agents that are gone:\n%s", out)
	}
}
