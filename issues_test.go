package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func boardConfig(start time.Time) string {
	return fmt.Sprintf(`{"base":"main","tracker":{"kind":"markdown","dir":"plan","prefix":"KD","cycle_start":%q,"cycle_weeks":2}}`, start.Format(time.DateOnly))
}

// newBoard starts 15 days into two-week cycles: in cycle 2.
func newBoard(t *testing.T) sandbox {
	t.Helper()
	s := newSandbox(t, boardConfig(time.Now().AddDate(0, 0, -15)))
	s.write("plan/initiatives/self-serve.md", "---\nowner: ana\n---\n# Partners run without us\n")
	s.write("plan/projects/statements.md", "---\ninitiative: self-serve\nlead: ana\nstart: 2026-01-05\ntarget: 2026-01-23\nmilestones: [export, send]\n---\n# Statements\n## Why\n## What\n## How\n")
	s.gh(`[]`)
	return s
}

func (s sandbox) gh(prs string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.bin, "gh"), []byte("#!/bin/sh\necho '"+prs+"'\n"), 0o755); err != nil {
		s.t.Fatal(err)
	}
}

func (s sandbox) issue(n int, header string) {
	s.t.Helper()
	s.write(fmt.Sprintf("plan/issues/KD-%d-x.md", n), "---\n"+header+"\n---\n# Task "+fmt.Sprint(n)+"\n")
}

func TestStatusComesFromGit(t *testing.T) {
	s := newBoard(t)
	for n := 1; n <= 12; n++ {
		s.issue(n, "status: todo\nowner: ana\ncycle: 2")
	}
	s.issue(13, "status: done\nowner: ana")
	s.git("branch", "feat/kd-1-export")
	s.git("branch", "feat/KD-12-other") // must not match KD-1 or KD-2
	s.gh(`[
	 {"state":"OPEN","headRefName":"feat/kd-3"},
	 {"state":"OPEN","isDraft":true,"headRefName":"feat/kd-4"},
	 {"state":"MERGED","baseRefName":"main","headRefName":"feat/kd-5-x","mergedAt":"2026-01-01T00:00:00Z"},
	 {"state":"CLOSED","headRefName":"kd-6"},
	 {"state":"MERGED","baseRefName":"main","headRefName":"kd-7","mergedAt":"2026-01-01T00:00:00Z"},
	 {"state":"OPEN","headRefName":"kd-7-again"}]`)
	out, _ := s.shell("factory issues --all", "")
	for id, want := range map[string]string{
		"KD-1": "in progress", "KD-2": "todo", "KD-3": "in review", "KD-4": "in progress", "KD-5": "done",
		"KD-6": "todo", "KD-7": "in review", "KD-12": "in progress", "KD-13": "done",
	} {
		if !strings.Contains(out, fmt.Sprintf("%-8s %-11s ", id, want)) {
			t.Errorf("%s is not %s:\n%s", id, want, out)
		}
	}
	if out, _ := s.shell("factory issues", ""); strings.Contains(out, "KD-5 ") {
		t.Errorf("lists finished work:\n%s", out)
	}
	if err := os.Remove(filepath.Join(s.bin, "gh")); err != nil {
		t.Fatal(err)
	}
	s.want("factory issues", 0, "GitHub did not answer")
}

func TestNext(t *testing.T) {
	s := newBoard(t)
	s.want("factory issues next", 0, "nothing in cycle 2 can start")
	s.issue(1, "status: todo\npriority: low\nowner: ana\ncycle: 1") // left over
	s.want("factory issues next", 0, "KD-1 Task 1")
	s.issue(2, "status: todo\npriority: urgent\nowner: ana\ncycle: 3") // later
	s.issue(3, "status: todo\npriority: urgent\nowner: ana")           // not planned
	s.issue(4, "status: backlog\npriority: urgent")
	s.issue(5, "status: todo\npriority: high\nowner: ana\ncycle: 2\nblocked_by: [KD-1]")
	s.want("factory issues next", 0, "KD-1 Task 1")
	s.gh(`[{"state":"OPEN","headRefName":"feat/kd-1"}]`)
	s.want("factory issues next", 0, "nothing in cycle 2 can start") // KD-5 waits for the merge
	s.gh(`[{"state":"MERGED","baseRefName":"main","headRefName":"feat/kd-1","mergedAt":"2026-01-01T00:00:00Z"}]`)
	s.want("factory issues next", 0, "KD-5 Task 5")
	// With an owner, the more important issue of someone else is not taken.
	s.issue(6, "status: todo\npriority: urgent\nowner: rui\ncycle: 2")
	s.want("factory issues next", 0, "KD-6 Task 6")
	s.want("factory issues next ana", 0, "KD-5 Task 5")
	s.want("factory issues next eva", 0, "nothing of eva in cycle 2 can start")
}

func TestNewIssue(t *testing.T) {
	s := newBoard(t)
	s.issue(41, "status: canceled")
	s.commit()
	s.git("rm", "-q", "plan/issues/KD-41-x.md")
	s.want(`factory issues new "Export cobrança as CSV: v2" priority=high project=statements`, 0, "plan/issues/KD-42-export-cobrança-as-csv-v2.md")
	s.want("cat plan/issues/KD-42*", 0, "---\nstatus: triage\npriority: high\nowner:\nproject: statements\n---\n# Export cobrança as CSV: v2\n")
	s.want("factory issues check", 0, "1 issues, 1 projects, 1 initiatives: ok")
	s.want(`factory issues new x colour=red`, 1, "not key=value")

	// Agents in two worktrees must not take one number.
	s.git("worktree", "add", "-q", "../other")
	s.want("(cd ../other && factory issues new there) & factory issues new here; wait; ls plan/issues ../other/plan/issues | grep -cE 'KD-4[34]-'", 0, "2")
	s.want("ls plan/issues ../other/plan/issues | grep -oE 'KD-4[34]' | sort -u | wc -l", 0, "2")
}

func TestCheck(t *testing.T) {
	good := "status: todo\nowner: ana\ncycle: 2\nproject: statements\nmilestone: export"
	for name, c := range map[string]struct{ file, text, want string }{
		"no header":       {"issues/KD-1.md", "# x\n", "without a --- header"},
		"name":            {"issues/one.md", "---\nstatus: triage\n---\n# x\n", "must start with KD-"},
		"derived status":  {"issues/KD-1.md", "---\nstatus: in review\n---\n# x\n", "pull requests decide"},
		"typo":            {"issues/KD-1.md", "---\nstatus: triage\nprioritty: low\n---\n# x\n", `unknown key "prioritty"`},
		"user story":      {"issues/KD-1.md", "---\nstatus: triage\n---\n# As a user, I want to export\n", "user story"},
		"história":        {"issues/KD-1.md", "---\nstatus: triage\n---\n# Como um parceiro, eu quero exportar\n", "user story"},
		"no owner":        {"issues/KD-1.md", "---\nstatus: todo\n---\n# x\n", "has no owner"},
		"two owners":      {"issues/KD-1.md", "---\nstatus: todo\nowner: ana, rui\n---\n# x\n", "one owner"},
		"no milestone":    {"issues/KD-1.md", "---\nstatus: triage\nproject: statements\nmilestone: nope\n---\n# x\n", "no milestone"},
		"no blocker":      {"issues/KD-1.md", "---\nstatus: triage\nblocked_by: [KD-9]\n---\n# x\n", "no issue KD-9"},
		"loop":            {"issues/KD-1.md", "---\nstatus: triage\nblocked_by: KD-1\nparent: KD-1\n---\n# x\n", "leads back"},
		"same id":         {"issues/KD-2-again.md", "---\nstatus: triage\n---\n# x\n", "KD-2 is also"},
		"cycle, backlog":  {"issues/KD-1.md", "---\nstatus: backlog\ncycle: 2\n---\n# x\n", "still in backlog"},
		"a design alone":  {"designs/p.md", "# x\n", "name of its project"},
		"no initiative":   {"projects/p.md", "---\nlead: ana\nstart: 2026-01-01\ntarget: 2026-01-08\n---\n## Why\n## What\n## How\n", "serves an initiative"},
		"too long":        {"projects/p.md", "---\ninitiative: self-serve\nlead: ana\nstart: 2026-01-01\ntarget: 2026-03-01\n---\n## Why\n## What\n## How\n", "longer than 3 weeks"},
		"too many people": {"projects/p.md", "---\ninitiative: self-serve\nlead: ana\nmembers: [a, b, c, d]\nstart: 2026-01-01\ntarget: 2026-01-08\n---\n## Why\n## What\n## How\n", "1-3 people"},
		"no spec":         {"projects/p.md", "---\ninitiative: self-serve\nlead: ana\nstart: 2026-01-01\ntarget: 2026-01-08\n---\n## Why\n", "no ## What"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newBoard(t)
			s.issue(2, good)
			s.want("factory issues check", 0, "ok")
			s.write("plan/"+c.file, c.text)
			s.want("factory issues check", 1, c.want)
		})
	}
}

func TestAFinishedMilestoneIsDue(t *testing.T) {
	s := newBoard(t)
	s.issue(1, "status: todo\nowner: ana\ncycle: 2\nproject: statements\nmilestone: export")
	s.issue(2, "status: canceled\nproject: statements\nmilestone: export")
	s.issue(3, "status: todo\nowner: ana\ncycle: 2\nproject: statements\nmilestone: send")
	s.commit()
	s.want("factory due", 0, "nothing is due")
	s.gh(`[{"state":"MERGED","baseRefName":"main","headRefName":"kd-1","mergedAt":"2026-01-01T00:00:00Z"}]`)
	s.want("factory due", 0, "reflect: milestone delivered: statements / export")
	if out, _ := s.shell("factory due", ""); strings.Contains(out, "send") {
		t.Error(out)
	}
}

func TestSubIssuesFinishTheirParent(t *testing.T) {
	s := newBoard(t)
	s.issue(1, "status: todo\nowner: ana\ncycle: 2")
	s.issue(2, "status: todo\nowner: ana\ncycle: 2\nparent: KD-1")
	s.issue(3, "status: todo\nowner: ana\ncycle: 2\nparent: KD-1")
	s.want("factory issues next", 0, "KD-2")
	s.gh(`[{"state":"MERGED","baseRefName":"main","headRefName":"kd-2","mergedAt":"2026-01-01T00:00:00Z"}]`)
	s.want("factory issues", 0, "KD-1     in progress")
	s.issue(3, "status: canceled\nparent: KD-1")
	s.want("factory issues --all", 0, "KD-1     done")
}

func TestTrackerConfig(t *testing.T) {
	for cfg, want := range map[string]string{
		`{"kind":"jira"}`:   "not linear or markdown",
		`{"kind":"linear"}`: `needs "team"`,
		`{"kind":"markdown","dir":"../x","prefix":"KD","cycle_start":"2026-01-05","cycle_weeks":2}`: "inside the repository",
		`{"kind":"markdown","dir":"x","prefix":"KD","cycle_start":"2026-01-05"}`:                    "cycle_weeks",
		`{"kind":"linear","team":"BE"}`: "reads only markdown",
	} {
		t.Run(want, func(t *testing.T) {
			newSandbox(t, `{"tracker":`+cfg+`}`).want("factory issues", 1, want)
		})
	}
}

func TestMilestoneIsRecordedOnce(t *testing.T) {
	s := newSandbox(t, "{}")
	s.want("factory milestone a; factory milestone a; factory milestone b; factory due | grep -c correct", 0, "2")
}

func TestAStackLandsWithItsBase(t *testing.T) {
	s := newBoard(t)
	s.issue(1, "status: todo\nowner: ana\ncycle: 2")
	s.issue(2, "status: todo\nowner: ana\ncycle: 2\nblocked_by: [KD-1]")
	s.issue(3, "status: todo\nowner: ana\ncycle: 2\nblocked_by: ['KD-2']")
	child := `{"state":"MERGED","headRefName":"kd-2","baseRefName":"kd-1","mergedAt":"2026-01-02T00:00:00Z"}`
	s.gh(`[` + child + `,{"state":"OPEN","headRefName":"kd-1","baseRefName":"main"}]`)
	s.want("factory issues", 0, "KD-2     in review")
	s.want("factory issues next", 0, "nothing in cycle 2 can start")
	s.gh(`[` + child + `,{"state":"MERGED","headRefName":"kd-1","baseRefName":"main","mergedAt":"2026-01-03T00:00:00Z"}]`)
	s.want("factory issues --all", 0, "KD-2     done")
	// Merged into a base that had already landed: the trunk never got it.
	s.gh(`[` + child + `,{"state":"MERGED","headRefName":"kd-1","baseRefName":"main","mergedAt":"2026-01-01T00:00:00Z"}]`)
	s.want("factory issues", 0, "KD-2     in progress")
}

func TestARetryAfterAClosedPullRequest(t *testing.T) {
	s := newBoard(t)
	s.issue(1, "status: todo\nowner: ana\ncycle: 2")
	s.git("branch", "feat/kd-1")
	s.gh(`[{"state":"CLOSED","headRefName":"feat/kd-1","baseRefName":"main"}]`)
	s.want("factory issues next", 0, "KD-1 Task")
	s.git("branch", "feat/kd-1-retry")
	s.want("factory issues next", 0, "nothing in cycle")
}

func TestReadyBeatsDraft(t *testing.T) {
	s := newBoard(t)
	s.issue(1, "status: todo\nowner: ana\ncycle: 2")
	draft, ready := `{"state":"OPEN","isDraft":true,"headRefName":"kd-1-a"}`, `{"state":"OPEN","headRefName":"kd-1-b"}`
	for _, prs := range []string{draft + "," + ready, ready + "," + draft} {
		s.gh("[" + prs + "]")
		s.want("factory issues", 0, "KD-1     in review")
	}
}

func TestAnUnknownPriorityComesLast(t *testing.T) {
	s := newBoard(t)
	s.issue(1, "status: todo\nowner: ana\ncycle: 2")
	s.issue(2, "status: todo\npriority: Low\nowner: ana\ncycle: 2")
	s.want("factory issues next", 0, "KD-1")
}

func TestAMilestoneCountsWhenItIsNoticed(t *testing.T) {
	s := newBoard(t)
	s.issue(1, "status: done\nowner: ana\nproject: statements\nmilestone: export")
	s.issue(2, "status: todo\nowner: ana\nproject: statements\nmilestone: export")
	s.commit()
	ran := `{"at":"2026-12-15T00:00:00Z","kind":"ran","job":"%s"}\n`
	s.want("mkdir -p .git/factory; printf '"+ran+ran+"' correct reflect > .git/factory/events.jsonl; factory due", 0, "nothing is due")
	s.issue(2, "status: canceled\nproject: statements\nmilestone: export")
	s.want("factory due", 0, "milestone delivered: statements / export")
	later := `{"at":"2099-01-01T00:00:00Z","kind":"ran","job":"%s"}\n`
	s.want("printf '"+later+later+"' correct reflect >> .git/factory/events.jsonl; factory due", 0, "nothing is due")
	s.write("plan/issues/KD-1-x.md", "---\nstatus: done\nowner: ana\nproject: statements\nmilestone: export\n---\n# Typo fixed\n")
	s.commit()
	s.want("factory due", 0, "nothing is due")
	s.want("grep -c milestone .git/factory/events.jsonl", 0, "1")
}

func TestOnePullRequestForInseparableIssues(t *testing.T) {
	s := newBoard(t)
	s.issue(1, "status: todo\nowner: ana\ncycle: 2")
	s.issue(2, "status: todo\nowner: ana\ncycle: 2")
	s.gh(`[{"state":"OPEN","headRefName":"feat/kd-1-kd-2-export","baseRefName":"main"}]`)
	s.want("factory issues", 0, "KD-1     in review")
	s.want("factory issues", 0, "KD-2     in review")
}
