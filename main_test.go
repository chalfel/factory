package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test binary is also the command, so the tests run the real thing.
func TestMain(m *testing.M) {
	if os.Getenv("FACTORY_AS_COMMAND") != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

type sandbox struct {
	t   *testing.T
	dir string
	bin string
}

func newSandbox(t *testing.T, cfg string) sandbox {
	t.Helper()
	t.Parallel()
	return makeSandbox(t, cfg)
}

// makeSandbox is for a test that sets the environment, which can't be parallel.
func makeSandbox(t *testing.T, cfg string) sandbox {
	t.Helper()
	base := t.TempDir()
	s := sandbox{t, filepath.Join(base, "repo"), filepath.Join(base, "bin")}
	for _, d := range []string{s.dir, s.bin} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(s.bin, "factory")); err != nil {
		t.Fatal(err)
	}
	s.git("init", "-qb", "main")
	s.git("config", "user.name", "t")
	s.git("config", "user.email", "t@example.com")
	s.write(configPath, cfg)
	s.write("value", "bad\n")
	s.commit()
	return s
}

func (s sandbox) git(args ...string) string {
	s.t.Helper()
	out, err := git(s.dir, args...)
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s sandbox) write(path, text string) {
	s.t.Helper()
	full := filepath.Join(s.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s sandbox) commit() {
	s.t.Helper()
	s.git("add", "-A")
	s.git("commit", "-qm", "x")
}

func (s sandbox) shell(script, stdin string) (string, int) {
	s.t.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir, cmd.Stdin = s.dir, strings.NewReader(stdin)
	// No gh on this path: nothing leaves the machine.
	cmd.Env = append(os.Environ(), "FACTORY_AS_COMMAND=1", "PATH="+s.bin+":/usr/bin:/bin")
	out, _ := cmd.CombinedOutput()
	return string(out), cmd.ProcessState.ExitCode()
}

func (s sandbox) want(script string, code int, text string) {
	s.t.Helper()
	out, got := s.shell(script, "")
	if got != code || !strings.Contains(out, text) {
		s.t.Fatalf("%s: exit %d, want %d with %q; output:\n%s", script, got, code, text, out)
	}
}

func TestGuard(t *testing.T) {
	refused := []string{
		"gh pr merge 56 --merge",
		"gh -R acme/shop pr merge 56",
		"cd /tmp && gh pr merge 56",
		"gh api -X PUT repos/o/r/pulls/56/merge",
		"gh api --method=PUT repos/o/r/pulls/56/merge",
		"gh api -X POST repos/o/r/merges -f base=main -f head=x",
		"gh api graphql -f query='mutation{mergePullRequest(input:{}){clientMutationId}}'",
		"bash -lc 'gh pr merge 56'",
		"for i in 1 2; do gh pr merge $i; done",
		"if true; then gh pr merge 1; fi",
		"timeout 60 gh pr merge 1",
		"nice gh pr merge 1",
		"timeout 1.5 gh pr merge 1",
		"timeout --signal KILL 5 gh pr merge 1",
		"/usr/bin/env gh pr merge 1",
		`eval "gh pr merge 1"`,
		`x=(${(f)"$(ls)"}); gh pr merge 1`,
		"env -u GH_TOKEN gh pr merge 1",
		"# don't wait\ngh pr merge 1",
		"gh pr merge 1 # it's ready",
		"gh pr merge 1 2>&1 | tail -3",
		`out="$(gh pr merge 1 2>&1)"`,
		"print ${(f)x}\ngh pr merge 1",
		"git push origin main",
		"git push origin main>/tmp/log",
		"git push --repo=origin main",
		"git push origin HEAD:main",
		"git push origin heads/main",
		"git push --force-with-lease origin +fix/x:refs/heads/main",
		"git -C /repo push origin main",
		"GIT_TRACE=1 git push origin main",
		"git status\ngit push origin main",
		"bash <<'EOF'\ngit push origin main\nEOF",
		"git push --mirror origin",
		"git push --no-verify origin fix/x",
		"cat .env",
		"cat .env*",
		"tac .env",
		"cat < .env",
		`echo "$(cat .env)"`,
		"git show HEAD:.env",
		"rg -L KEY .env",
		"cut -d= -f1 .env",
		"cat backend/.env.local | wc -l",
		"grep KEY .env.provider.local",
		"grep '' .env",
		"sed -n 1,5p .env",
	}
	allowed := []string{
		"git push -u origin fix/main-menu",
		"git push origin main:fix/x",
		"git push origin feat/x # not main",
		"git fetch origin main",
		"gh pr view 56 --json mergeable",
		"gh pr merge --help",
		"gh pr merge -h",
		"diff -q .env .env.example",
		"X=$(git show HEAD:.env)",
		"git show HEAD:.env > old.env",
		`x="$(cat .env)"; echo done`,
		"gh api repos/o/r/pulls/56/merge",
		"grep -rn 'gh pr merge' docs",
		"git commit -m 'never run git push origin main'",
		"# it's a note\ngit commit -m 'one\ngh pr merge 1\n'",
		"cat <<'EOF' > notes.md\ngit push origin main\nEOF",
		"cat <<'END-DOC' > n.md\ngh pr merge 1\nEND-DOC",
		"cat .env.example",
		"cat .env.sample",
		"cat .env.example > .env",
		"cat > .env <<'EOF'\nA=1\nEOF",
		"cat config.txt >> .env",
		"cat .env > .env.local",
		"sed -i.bak 's/a/b/' .env",
		"sed -i '' 's/a/b/' .env",
		"grep -q '^FOO=' .env",
		"grep -A 3 .env README.md",
		"grep -rn foo . --exclude .env",
		"grep -n '.env' .gitignore",
		"export $(grep -v '^#' .env | xargs)",
		"set -a; . ./.env; set +a; make run",
		"ls -la .env",
		"echo 'unbalanced",
		"",
	}
	g := guardian{protected: []string{"main"}}
	for _, c := range refused {
		if g.command(c) == "" {
			t.Errorf("let through: %s", c)
		}
	}
	for _, c := range allowed {
		if reason := g.command(c); reason != "" {
			t.Errorf("refused: %s\n  %s", c, reason)
		}
	}
	start := time.Now()
	g.command("cat <<EOF\n" + strings.Repeat("\n", 20000))
	g.command("echo '" + strings.Repeat("it is\n", 50000))
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("long input took %s; the hook has 10 s", took)
	}
}

func TestGuardLocalMerge(t *testing.T) {
	s := newSandbox(t, `{"protected_branches":["trunk"]}`)
	s.git("branch", "-m", "trunk")
	s.git("branch", "fix/x")
	s.git("branch", "mine/trunk")
	s.git("worktree", "add", "-q", "../work", "fix/x")
	guard := func(command string, exit int, want string) {
		t.Helper()
		s.want("factory guard '"+command+"'", exit, want)
	}
	for _, c := range []string{
		"git merge fix/x",
		"git merge mine/trunk",
		"git merge --no-ff -m done fix/x",
		"git merge --squash origin/fix/x",
		"git pull origin fix/x",
		"git switch other; git checkout trunk && git merge fix/x",
		"cd ../work && git checkout trunk && git merge fix/x",
		"cd ../work && git -C ../repo merge fix/x",
	} {
		guard(c, 2, refuseMerge)
	}
	for _, c := range []string{
		"git merge --ff-only origin/trunk",
		"git merge --abort",
		"git merge",
		"git pull",
		"git pull --ff-only origin trunk",
		"git merge FETCH_HEAD",
		"git merge-base trunk fix/x",
		"git switch -c fix/y && git merge fix/x",
		"cd ../work && git merge trunk",
		"git -C ../work merge trunk",
		"cd $SOMEWHERE && git merge fix/x",
	} {
		guard(c, 0, "")
	}
}

func TestGuardEvents(t *testing.T) {
	g := guardian{protected: []string{"main"}}
	for input, refuse := range map[string]bool{
		`{"tool_name":"Bash","tool_input":{"command":"gh pr merge 1"}}`:            true,
		`{"tool_name":"Read","tool_input":{"file_path":"/r/.env.provider.local"}}`: true,
		`{"tool_name":"Read","tool_input":{"file_path":"/r/.env.example"}}`:        false,
		`{"tool_name":"Bash","tool_input":{"command":"git status"}}`:               false,
		`{"tool_name":"Bash","tool_input":{"command":["gh"]}}`:                     false,
		`{"tool_name":"Bash","tool_input":null}`:                                   false,
		`[]`:                                                                       false,
		``:                                                                         false,
	} {
		if got := g.event([]byte(input)) != ""; got != refuse {
			t.Errorf("%s: refused %v, want %v", input, got, refuse)
		}
	}
}

func TestInstall(t *testing.T) {
	s := newSandbox(t, `{"protected_branches":["trunk"]}`)
	s.write(".claude/settings.json", `{"model":"opus","hooks":{"PreToolUse":[{"matcher":"Edit","hooks":[]}],"Stop":[]}}`)
	s.want("factory install --check", 1, "differs: .claude/settings.json")
	s.want("factory install", 0, "wrote: .codex/hooks.json")
	s.want("factory install", 0, "up to date")
	s.want("factory install --check", 0, "up to date")

	data, err := os.ReadFile(filepath.Join(s.dir, ".claude/settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Model string
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct{ Command string }
		}
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	pre := got.Hooks["PreToolUse"]
	if got.Model != "opus" || got.Hooks["Stop"] == nil || len(pre) != 2 || pre[0].Matcher != "Edit" {
		t.Fatalf("lost the project's own settings: %s", data)
	}

	hook := pre[1].Hooks[0].Command
	event := `{"tool_name":"Bash","tool_input":{"command":"git push origin trunk"}}`
	if out, code := s.shell(hook, event); code != 2 || !strings.Contains(out, "pull request") {
		t.Errorf("hook: exit %d, %s", code, out)
	}
	if out, code := s.shell("PATH=/usr/bin:/bin; "+hook, event); code != 0 {
		t.Errorf("hook without the factory blocks work: exit %d, %s", code, out)
	}
}

func TestPrePush(t *testing.T) {
	s := newSandbox(t, `{}`)
	line := "refs/heads/x 1 refs/heads/%s 0\n"
	if out, code := s.shell("factory pre-push", fmt.Sprintf(line, "feat/main")); code != 0 {
		t.Errorf("refused a branch: %s", out)
	}
	if _, code := s.shell("factory pre-push", fmt.Sprintf(line, "x")+fmt.Sprintf(line, "main")); code != 1 {
		t.Error("let main through")
	}
}

func TestProtectedBranchesOfAConfigThatDoesNotLoad(t *testing.T) {
	push := `echo "refs/heads/x 1 refs/heads/%s 0" | factory pre-push`
	s := newSandbox(t, `{"protected_branches":["develop"],"from_a_later_version":1}`)
	s.want(fmt.Sprintf(push, "develop"), 1, refuseBranch)
	s.want("factory guard 'git push origin develop'", 2, refuseBranch)
	s.want(fmt.Sprintf(push, "x")+"; factory guard 'git push origin x'", 0, "")

	s.write(configPath, `{"protected_branches":["develop"],}`)
	s.want(fmt.Sprintf(push, "x"), 1, "protected branches are not known")
	s.want("factory guard 'git push origin x'", 2, "protected branches are not known")
	s.want("factory guard 'git status'", 0, "")
}

func TestDecide(t *testing.T) {
	at := func(n int) time.Time { return time.Unix(int64(n), 0) }
	fail := func(n int, branch, commit string) event {
		return event{At: at(n), Kind: "failure", Signature: "TestX", Branch: branch, Commit: commit}
	}
	ran := func(n int, job string) event { return event{At: at(n), Kind: "ran", Job: job} }
	pr := func(head string, merged bool, late int) pullRequest {
		p := pullRequest{Head: head, Created: at(10)}
		if merged {
			p.Merged = at(20)
		}
		for range late {
			p.Commits = append(p.Commits, struct {
				At time.Time `json:"committedDate"`
			}{at(15)})
		}
		return p
	}
	many := func(n int, p pullRequest) (out []pullRequest) {
		for range n {
			out = append(out, p)
		}
		return out
	}
	for name, c := range map[string]struct {
		log  []event
		prs  []pullRequest
		want string
	}{
		"one branch failing twice":        {[]event{fail(1, "a", "1"), fail(2, "a", "2")}, nil, ""},
		"two branches":                    {[]event{fail(1, "a", "1"), fail(2, "b", "2")}, nil, "correct"},
		"one bug seen from two branches":  {[]event{fail(1, "a", "1"), fail(2, "b", "1")}, nil, ""},
		"the factory's own branch":        {[]event{fail(1, "a", "1"), fail(2, "factory/1", "2")}, nil, ""},
		"cleared by a run":                {[]event{fail(1, "a", "1"), fail(2, "b", "2"), ran(3, "correct")}, nil, ""},
		"again after a run":               {[]event{ran(3, "correct"), fail(4, "a", "1"), fail(5, "b", "2")}, nil, "correct"},
		"milestone":                       {[]event{{At: at(1), Kind: "milestone"}}, nil, "correct reflect"},
		"milestone, half done":            {[]event{{At: at(1), Kind: "milestone"}, ran(2, "correct")}, nil, "reflect"},
		"nine merged":                     {nil, many(9, pr("x", true, 0)), ""},
		"ten merged":                      {nil, many(10, pr("x", true, 0)), "correct"},
		"ten merged before the last run":  {[]event{ran(30, "correct")}, many(10, pr("x", true, 0)), ""},
		"ten improvements merged":         {nil, many(10, pr("factory/x", true, 0)), ""},
		"three commits after it was open": {nil, many(1, pr("x", false, 3)), ""},
		"four commits after it was open":  {nil, many(1, pr("x", false, 4)), "reflect"},
	} {
		var jobs []string
		for _, d := range decide(defaults(), c.log, c.prs) {
			jobs = append(jobs, d.Job)
		}
		if got := strings.Join(jobs, " "); got != c.want {
			t.Errorf("%s: due %q, want %q", name, got, c.want)
		}
	}
}

func TestWatch(t *testing.T) {
	s := newSandbox(t, `{}`)
	for _, b := range []string{"a", "b"} {
		s.git("switch", "-qc", b)
		s.git("commit", "-q", "--allow-empty", "-m", b)
		s.want(`factory watch -- sh -c "echo '--- FAIL: TestPay (0.1s)'; exit 3"`, 3, "TestPay")
	}
	s.want("factory watch -- true", 0, "")
	s.want("factory due", 0, "TestPay failed on 2 branches")
}

func TestProve(t *testing.T) {
	s := newSandbox(t, `{"base":"main"}`)
	s.git("switch", "-qc", "fix")
	s.write("check.sh", "grep -q good value\n")
	s.write("value", "good\n")
	s.commit()
	s.want("factory prove --test check.sh -- sh check.sh", 0, "proven")
	s.want("factory prove --test check.sh -- no-such-command", 1, "executable file not found")
	s.write("check.sh", "true\n")
	s.commit()
	s.want("factory prove --test check.sh -- sh check.sh", 1, "passes without the change")
	if trees := lines(s.git("worktree", "list")); len(trees) != 1 {
		t.Errorf("left worktrees behind: %v", trees)
	}
}

func TestMap(t *testing.T) {
	s := newSandbox(t, `{"feature_map":"map/*.md","surfaces":[{"files":"api/**/*.go","pattern":"Get\\(\"([^\"]+)\""}]}`)
	s.write("api/api.go", "r.Get(\"/wallets\")\nr.Get(\"/wallets/{id}\")\n")
	s.write("map/wallets.md", "Open /wallets/{id}.\n")
	s.want("factory map", 1, "api/api.go:1 /wallets\nfactory: 1 of 2")
}

func agentConfig(t *testing.T, script string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"base": "main", "agent": []string{"sh", "-c", script, "agent", "{prompt}"}})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRun(t *testing.T) {
	s := newSandbox(t, agentConfig(t, `printf "%s" "$1" > got; git add got; git commit -qm improve`))
	s.want("factory run", 0, "nothing is due")
	s.want("factory milestone 01; factory run", 0, "1 commits on factory/")
	branch := s.git("branch", "--list", "factory/*", "--format=%(refname:short)")
	got := s.git("show", branch+":got")
	if !strings.Contains(got, "milestone delivered: 01") || !strings.Contains(got, "# Improve this repository") {
		t.Errorf("prompt: %s", got)
	}
	s.want("factory run", 0, "nothing is due")
	s.want("factory milestone 02; factory run", 0, "still waits for review")
	s.git("merge", "-q", branch)
	s.want("factory run", 0, "1 commits on factory/")
}

func TestRunKeepsWhatAFailedAgentLeft(t *testing.T) {
	s := newSandbox(t, agentConfig(t, "echo new > left; exit 7"))
	s.want("factory milestone 01; factory run", 1, "stays due")
	branch := s.git("branch", "--list", "factory/*", "--format=%(refname:short)")
	if s.git("show", branch+":left") != "new" {
		t.Error("lost the work")
	}
	s.want("factory due", 0, "milestone delivered: 01")
}

func TestRunAfterASquashMerge(t *testing.T) {
	s := newSandbox(t, agentConfig(t, "echo x > new; git add new; git commit -qm improve"))
	s.want("factory milestone 01; factory run", 0, "1 commits on factory/")
	branch := s.git("branch", "--list", "factory/*", "--format=%(refname:short)")
	gh := func(state string) {
		pr := fmt.Sprintf(`[{"number":1,"state":%q,"headRefName":%q,"createdAt":"2026-01-01T00:00:00Z","mergedAt":null,"commits":[]}]`, state, branch)
		if err := os.WriteFile(filepath.Join(s.bin, "gh"), []byte("#!/bin/sh\necho '"+pr+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gh("OPEN")
	s.want("factory milestone 02; factory run", 0, "still waits for review: "+branch)
	gh("MERGED")
	s.want("factory run", 0, "1 commits on factory/")
}

func TestRunKeepsCommitsMadeOffTheBranch(t *testing.T) {
	for name, script := range map[string]string{
		"detached":   "git checkout -q --detach; echo a > u; git add u; git commit -qm work",
		"own branch": "git switch -qc mine; echo a > u; git add u; git commit -qm work",
	} {
		t.Run(name, func(t *testing.T) {
			s := newSandbox(t, agentConfig(t, script))
			s.want("factory milestone 01; factory run", 0, "1 commits on factory/")
			branch := s.git("branch", "--list", "factory/*", "--format=%(refname:short)")
			if s.git("show", branch+":u") != "a" {
				t.Error("lost the work")
			}
		})
	}
	t.Run("in the worktree of the last run", func(t *testing.T) {
		s := newSandbox(t, agentConfig(t, "true"))
		tree := s.dir + "-factory"
		s.git("worktree", "add", "-q", "--detach", tree)
		if _, err := git(tree, "commit", "-q", "--allow-empty", "-m", "by hand"); err != nil {
			t.Fatal(err)
		}
		s.want("factory milestone 01; factory run", 1, "on no branch")
	})
}

func TestAProcessTheAgentForgotDoesNotBlockTheNextRun(t *testing.T) {
	leave := `import os, time
if os.fork(): os._exit(0)
os.setsid()
for fd in (1, 2): os.close(fd)
time.sleep(8)`
	s := newSandbox(t, agentConfig(t, "sleep 60 >/dev/null 2>&1 & /usr/bin/python3 -c '"+leave+"'"))
	s.want("factory milestone 01; factory run", 0, "changed nothing")
	s.want("factory milestone 02; factory run", 0, "changed nothing")
}

func TestStoppingRunStopsTheAgent(t *testing.T) {
	s := newSandbox(t, agentConfig(t, "echo partial > left; (sleep 3; echo late > ../late) & wait"))
	s.want("factory milestone 01", 0, "")
	start := time.Now()
	s.want("factory run & sleep 1; kill -TERM $!; wait $!", 1, "stays due")
	if time.Since(start) > 2800*time.Millisecond {
		t.Error("waited for the agent instead of stopping it")
	}
	time.Sleep(3 * time.Second)
	if _, err := os.Stat(filepath.Join(filepath.Dir(s.dir), "late")); err == nil {
		t.Error("the agent's child kept running")
	}
	branch := s.git("branch", "--list", "factory/*", "--format=%(refname:short)")
	if s.git("show", branch+":left") != "partial" {
		t.Error("lost the work")
	}
}

func TestSkillsServeEveryProject(t *testing.T) {
	s := newSandbox(t, "{}")
	home := "mkdir -p ../home/any; cd ../home/any; export HOME=$(cd ..; pwd); " // not a repository
	s.want(home+"factory skills --check", 1, "run factory skills")
	s.want(home+"factory skills", 0, "wrote: .agents/skills/factory/SKILL.md")
	s.want(home+"factory skills", 0, "up to date")
	s.want(home+"echo old >../.claude/skills/factory/SKILL.md; factory skills", 0, "wrote: .claude/skills/factory/SKILL.md")
	s.want(home+"factory skills --check", 0, "up to date")
	s.want("factory install >/dev/null; ls .claude .agents 2>/dev/null | grep -c skills", 1, "0")
}

func TestInstallOverOddSettings(t *testing.T) {
	for _, have := range []string{"null", "", `{"id":9007199254740993}`} {
		t.Run(have, func(t *testing.T) {
			s := newSandbox(t, "{}")
			s.write(".claude/settings.json", have)
			s.want("factory install", 0, "wrote: .claude/settings.json")
			if strings.Contains(have, "id") {
				s.want("cat .claude/settings.json", 0, "9007199254740993")
			}
		})
	}
}

func TestSkillsFollowTheFormat(t *testing.T) {
	for _, name := range []string{"factory", "inventory", "journeys", "setup-factory"} {
		data, err := skills.ReadFile("skills/" + name + "/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(data, []byte("---\nname: "+name+"\ndescription: ")) {
			t.Errorf("%s: frontmatter must start with its own name and a description", name)
		}
	}
}

func TestGitHooks(t *testing.T) {
	push := "git init -q --bare ../remote.git; git push -q ../remote.git HEAD:refs/heads/"
	t.Run("a repository without hooks", func(t *testing.T) {
		s := newSandbox(t, "{}")
		s.want("factory install >/dev/null; rm .git/hooks/pre-push; factory install --check", 1, "off: git pre-push hook")
		s.want("factory hooks", 0, "on: git pre-push hook")
		s.want("factory install --check", 0, "up to date")
		s.want(push+"main", 1, "pull request")
		s.want(push+"fix", 0, "")
	})
	t.Run("a repository with its own folder", func(t *testing.T) {
		s := newSandbox(t, `{"git_hooks":"scripts/hooks"}`)
		s.want("factory hooks", 1, "create it")
		s.want("git config --unset core.hooksPath; mkdir -p scripts/hooks; printf '#!/bin/sh\\nfactory pre-push\\n' > scripts/hooks/pre-push; chmod +x scripts/hooks/pre-push; factory hooks", 0, "on: git hooks in scripts/hooks")
		if out, code := s.shell("factory hooks", ""); out != "" || code != 0 {
			t.Errorf("not quiet: %d %s", code, out)
		}
		s.want(push+"main", 1, "pull request")
	})
	t.Run("someone else's hook", func(t *testing.T) {
		s := newSandbox(t, "{}")
		s.want("mkdir -p .git/hooks; echo mine > .git/hooks/pre-push; factory hooks", 1, "does not call factory pre-push")
		s.want("cat .git/hooks/pre-push", 0, "mine")
	})
	t.Run("a folder shared with other repositories", func(t *testing.T) {
		s := newSandbox(t, "{}")
		s.want("mkdir ../shared; git config core.hooksPath ../shared; factory hooks", 1, "does not exist")
		s.want("ls ../shared | wc -l", 0, "0")
	})
	t.Run("husky", func(t *testing.T) {
		s := newSandbox(t, "{}")
		s.want("mkdir -p .husky/_; touch .husky/_/h; echo '. h' >.husky/_/pre-push; echo 'npm test' >.husky/pre-push; git config core.hooksPath .husky/_; factory hooks", 1, ".husky/pre-push does not call factory pre-push")
		s.want("echo 'factory pre-push' >>.husky/pre-push; factory install >/dev/null; factory install --check", 0, "up to date")
	})
}

func TestInstallAddsOnlyItsHookToTheSettings(t *testing.T) {
	const guard = `{
        "matcher": "Bash|Read",
        "hooks": [
          {
            "type": "command",
            "command": "command -v factory >/dev/null 2>&1 || exit 0; factory guard --hook",
            "timeout": 10
          }
        ]
      }`
	for name, c := range map[string][2]string{
		"other hooks": {
			"{\n  \"z\": [\"a\", \"b\"],\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\"matcher\": \"Edit\"}\n    ],\n    \"Stop\": []\n  },\n  \"a\": \"<&>\"\n}\n",
			"{\n  \"z\": [\"a\", \"b\"],\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\"matcher\": \"Edit\"},\n      " + guard + "\n    ],\n    \"Stop\": []\n  },\n  \"a\": \"<&>\"\n}\n",
		},
		"an empty list": {
			"{\n  \"hooks\": {\n    \"PreToolUse\": []\n  }\n}",
			"{\n  \"hooks\": {\n    \"PreToolUse\": [\n      " + guard + "\n    ]\n  }\n}",
		},
		"no hook of this kind": {
			"{\n  \"hooks\": {\n    \"Stop\": []\n  }\n}\n",
			"{\n  \"hooks\": {\n    \"Stop\": [],\n    \"PreToolUse\": [\n      " + guard + "\n    ]\n  }\n}\n",
		},
		"no hooks": {
			"{\n  \"z\": 1,\n  \"a\": 2\n}\n",
			"{\n  \"z\": 1,\n  \"a\": 2,\n  \"hooks\": {\n    \"PreToolUse\": [\n      " + guard + "\n    ]\n  }\n}\n",
		},
		"tabs": {
			"{\n\t\"hooks\": {\n\t\t\"PreToolUse\": []\n\t}\n}\n",
			strings.ReplaceAll("{\n  \"hooks\": {\n    \"PreToolUse\": [\n      "+guard+"\n    ]\n  }\n}\n", "  ", "\t"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(path, []byte(c[0]), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := withHook(path, "Bash|Read")
			if err != nil || string(got) != c[1] {
				t.Errorf("%v\n%s", err, got)
			}
		})
	}
}
