package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// The guard stops an agent's slips. A determined caller can always spell a
// command in a way it does not see.
const (
	refuseMerge  = "Only the operator merges. Leave the pull request verified and hand it over."
	refuseBranch = "This branch changes only through a pull request. Push a short branch instead."
	refuseSkip   = "Do not skip the pre-push check. Run the check and push again."
	refuseUnread = "The protected branches are not known: %w. Fix it, then push."
	refuseSecret = "This file holds secrets, and reading it puts them in the conversation. Load it into the process that needs it."
)

func guard(args []string, in io.Reader) error {
	g := guardian{at: &place{dir: ".", branch: map[string]string{}}}
	g.protected, g.unread = protectedBranches()
	var reason string
	switch {
	case len(args) == 1 && args[0] == "--hook":
		data, err := io.ReadAll(in)
		if err != nil {
			return err
		}
		reason = g.event(data)
	case len(args) == 2 && args[0] == "--file":
		if isSecret(args[1]) {
			reason = refuseSecret
		}
	case len(args) == 1:
		reason = g.command(args[0])
	default:
		return errors.New("usage: factory guard '<command>' | --file <path> | --hook")
	}
	if reason != "" {
		fmt.Fprintln(os.Stderr, reason)
		return exit(2)
	}
	return nil
}

func prePush(in io.Reader) error {
	protected, err := protectedBranches()
	if err != nil {
		return fmt.Errorf(refuseUnread, err)
	}
	scan := bufio.NewScanner(in)
	for scan.Scan() {
		// <local ref> <local sha> <remote ref> <remote sha>
		f := strings.Fields(scan.Text())
		if len(f) == 4 && slices.Contains(protected, strings.TrimPrefix(f[2], "refs/heads/")) {
			return errors.New(refuseBranch)
		}
	}
	return scan.Err()
}

// protectedBranches reads them alone when the config as a whole does not load.
// A key from a later version must not leave the project's branches open.
func protectedBranches() ([]string, error) {
	r, err := openRepo(".")
	if err == nil {
		return r.cfg.ProtectedBranches, nil
	}
	cfg := struct {
		Branches []string `json:"protected_branches"`
	}{defaults().ProtectedBranches}
	root, notRepo := git(".", "rev-parse", "--show-toplevel")
	if notRepo != nil {
		return cfg.Branches, nil
	}
	data, unread := os.ReadFile(filepath.Join(root, configPath))
	if unread != nil || json.Unmarshal(data, &cfg) != nil {
		return nil, err
	}
	return cfg.Branches, nil
}

type guardian struct {
	protected []string
	unread    error // why the protected branches are not known
	at        *place
}

// place follows a command through the folders and branches it moves to,
// because "git switch main && git merge x" merges into main.
type place struct {
	dir    string // empty when it cannot be known
	branch map[string]string
}

func (c *place) in(dir string) string {
	switch {
	case c.dir == "" || strings.Contains(dir, "$"):
		return ""
	case filepath.IsAbs(dir):
		return filepath.Clean(dir)
	}
	return filepath.Join(c.dir, dir)
}

func (c *place) current(dir string) string {
	if dir == "" {
		return ""
	}
	if _, moved := c.branch[dir]; !moved {
		c.branch[dir], _ = git(dir, "branch", "--show-current")
	}
	return c.branch[dir]
}

// event lets through what it does not understand: a harness that changes its
// format must not stop all work.
func (g guardian) event(data []byte) string {
	var e struct {
		Tool  string `json:"tool_name"`
		Input struct {
			Command string `json:"command"`
			File    string `json:"file_path"`
		} `json:"tool_input"`
	}
	if json.Unmarshal(data, &e) != nil {
		return ""
	}
	if e.Input.Command != "" {
		return g.command(e.Input.Command)
	}
	if e.Tool == "Read" && isSecret(e.Input.File) {
		return refuseSecret
	}
	return ""
}

func (g guardian) command(text string) string {
	for _, lang := range []syntax.LangVariant{syntax.LangBash, syntax.LangZsh} {
		file, err := syntax.NewParser(syntax.Variant(lang)).Parse(strings.NewReader(text), "")
		if err == nil {
			return g.node(file, false)
		}
	}
	// Neither shell takes it whole: judge what stands on its own line.
	all := strings.Split(text, "\n")
	if len(all) == 1 {
		return ""
	}
	for _, line := range all {
		if reason := g.command(line); reason != "" {
			return reason
		}
	}
	return ""
}

// node finds the first refused command under n. hidden says that its output
// does not reach the conversation.
func (g guardian) node(n syntax.Node, hidden bool) (reason string) {
	syntax.Walk(n, func(n syntax.Node) bool {
		if reason != "" {
			return false
		}
		switch n := n.(type) {
		case *syntax.Stmt:
			quiet := hidden
			var script string
			var files []string
			for _, r := range n.Redirs {
				switch r.Op {
				case syntax.RdrIn:
					files = append(files, word(r.Word))
				case syntax.RdrOut, syntax.AppOut, syntax.RdrAll, syntax.AppAll, syntax.RdrClob:
					quiet = quiet || r.N == nil || r.N.Value == "1"
				case syntax.Hdoc, syntax.DashHdoc:
					script = word(r.Hdoc)
				}
			}
			if call, ok := n.Cmd.(*syntax.CallExpr); ok {
				args := make([]string, len(call.Args))
				for i, w := range call.Args {
					args[i] = word(w)
				}
				if len(args) > 0 && slices.Contains(readers, args[0]) {
					args = append(args, files...)
				}
				if len(args) > 0 && !quiet && (args[0] == "echo" || args[0] == "printf") {
					reason = g.printed(call)
				}
				if reason == "" {
					reason = g.call(args, quiet)
				}
				if reason == "" && script != "" && isShell(args) {
					reason = g.command(script)
				}
			}
			return reason == ""
		case *syntax.CmdSubst:
			// Captured output is shown only if someone prints it.
			for _, s := range n.Stmts {
				if reason = g.node(s, true); reason != "" {
					break
				}
			}
			return false
		}
		return true
	})
	return reason
}

// printed judges the substitutions whose output call puts on the screen.
func (g guardian) printed(call *syntax.CallExpr) (reason string) {
	for _, w := range call.Args {
		syntax.Walk(w, func(n syntax.Node) bool {
			if sub, ok := n.(*syntax.CmdSubst); ok {
				for _, s := range sub.Stmts {
					if reason == "" {
						reason = g.node(s, false)
					}
				}
				return false
			}
			return true
		})
	}
	return reason
}

// word is the text of w as far as it is known without running anything.
func word(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	var b strings.Builder
	var add func(parts []syntax.WordPart)
	add = func(parts []syntax.WordPart) {
		for _, p := range parts {
			switch p := p.(type) {
			case *syntax.Lit:
				b.WriteString(strings.ReplaceAll(p.Value, `\`, ""))
			case *syntax.SglQuoted:
				b.WriteString(p.Value)
			case *syntax.DblQuoted:
				add(p.Parts)
			default:
				b.WriteString("$")
			}
		}
	}
	add(w.Parts)
	return b.String()
}

var (
	wrappers = []string{"env", "command", "exec", "sudo", "time", "nohup", "timeout", "gtimeout", "nice", "xargs", "builtin"}
	readers  = []string{"cat", "bat", "head", "tail", "tac", "less", "more", "sed", "awk", "grep", "rg", "nl", "od", "xxd", "strings", "base64", "cut", "sort", "uniq", "diff"}
	// quiet searches answer yes or no, a count or a file name.
	quietSearch  = regexp.MustCompile(`^(-[a-zA-Z]*[qclL][a-zA-Z]*|--quiet|--count|--files-with(out)?-match(es)?)$`)
	wrapperArg   = regexp.MustCompile(`^(-.*|\d+(\.\d+)?[smhd]?|\w+=.*)$`)
	mergeByAPI   = regexp.MustCompile(`repos/[^/ ]+/[^/ ]+/merges\b|mergePullRequest|enablePullRequestAutoMerge`)
	pullMergeAPI = regexp.MustCompile(`pulls/[^/ ]+/merge\b`)
	putMethod    = regexp.MustCompile(`(?i)(-X|--method)[ =]?PUT`)
)

func isShell(args []string) bool {
	return len(args) > 0 && slices.Contains([]string{"sh", "bash", "zsh"}, path.Base(args[0]))
}

func isSecret(file string) bool {
	name := path.Base(file)
	if name != ".env" && !strings.HasPrefix(name, ".env.") && !strings.HasPrefix(name, ".env*") {
		return false
	}
	for _, public := range []string{".example", ".sample", ".template"} {
		if strings.HasSuffix(name, public) {
			return false
		}
	}
	return true
}

func (g guardian) call(args []string, hidden bool) string {
	for len(args) > 0 && slices.Contains(wrappers, path.Base(args[0])) {
		args = args[1:]
		for len(args) > 0 && wrapperArg.MatchString(args[0]) {
			skip := 1
			if slices.Contains([]string{"-u", "-n", "-I", "-P", "-s", "-k", "--signal", "--kill-after"}, args[0]) {
				skip = 2
			}
			args = args[min(skip, len(args)):]
		}
	}
	if len(args) == 0 {
		return ""
	}
	tool := path.Base(args[0])
	switch {
	case isShell(args):
		for i, a := range args[:len(args)-1] {
			if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.HasSuffix(a, "c") {
				return g.command(args[i+1])
			}
		}
	case tool == "cd" && len(args) > 1:
		if g.at != nil {
			g.at.dir = g.at.in(args[1])
		}
	case tool == "eval":
		return g.command(strings.Join(args[1:], " "))
	case tool == "gh":
		return gh(args[1:])
	case tool == "git":
		return g.git(args[1:], hidden)
	case slices.Contains(readers, tool) && !hidden:
		return read(tool, args[1:])
	}
	return ""
}

func gh(args []string) string {
	rest := operands(args, "-R", "--repo")
	if len(rest) > 1 && rest[0] == "pr" && rest[1] == "merge" && !slices.Contains(args, "--help") && !slices.Contains(args, "-h") {
		return refuseMerge
	}
	if len(rest) > 0 && rest[0] == "api" {
		line := strings.Join(args, " ")
		if mergeByAPI.MatchString(line) || pullMergeAPI.MatchString(line) && putMethod.MatchString(line) {
			return refuseMerge
		}
	}
	return ""
}

func (g guardian) git(args []string, hidden bool) string {
	dir := "."
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		skip := 1
		if args[0] == "-C" && len(args) > 1 {
			dir = args[1]
		}
		if slices.Contains([]string{"-C", "-c", "--git-dir", "--work-tree"}, args[0]) {
			skip = 2
		}
		args = args[min(skip, len(args)):]
	}
	if len(args) > 1 && args[0] == "show" && !hidden && slices.ContainsFunc(args[1:], func(a string) bool {
		_, file, ok := strings.Cut(a, ":")
		return ok && isSecret(file)
	}) {
		return refuseSecret
	}
	if len(args) > 1 && g.at != nil {
		if reason := g.local(args[0], args[1:], g.at.in(dir)); reason != "" {
			return reason
		}
	}
	if len(args) == 0 || args[0] != "push" {
		return ""
	}
	if g.unread != nil {
		return fmt.Errorf(refuseUnread, g.unread).Error()
	}
	args = args[1:]
	if slices.Contains(args, "--no-verify") {
		return refuseSkip
	}
	if slices.Contains(args, "--all") || slices.Contains(args, "--mirror") {
		return refuseBranch
	}
	refs := operands(args, "-o", "--push-option", "--receive-pack", "--exec")
	named := slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "--repo") })
	if !named && len(refs) > 0 {
		refs = refs[1:] // the remote
	}
	for _, ref := range refs {
		target := ref[strings.LastIndex(ref, ":")+1:]
		target = strings.TrimPrefix(strings.TrimPrefix(target, "+"), "refs/")
		target = strings.TrimPrefix(target, "heads/")
		if slices.Contains(g.protected, target) {
			return refuseBranch
		}
	}
	return ""
}

// local refuses to bring another branch into a protected one in this clone.
// Bringing it up to date with its own remote is not a merge of work.
func (g guardian) local(verb string, args []string, dir string) string {
	switch verb {
	case "checkout", "switch":
		for i, a := range args[:len(args)-1] {
			if slices.Contains([]string{"-b", "-B", "-c", "-C", "--create", "--force-create"}, a) {
				g.at.branch[dir] = args[i+1]
				return ""
			}
		}
		if to := operands(args); len(to) == 1 && dir != "" {
			// It can be the name of a file too.
			_, unknown := git(dir, "show-ref", "--verify", "--quiet", "refs/heads/"+to[0])
			if unknown == nil || slices.Contains(g.protected, to[0]) {
				g.at.branch[dir] = to[0]
			}
		}
	case "merge", "pull":
		branch := g.at.current(dir)
		if !slices.Contains(g.protected, branch) {
			return ""
		}
		from := operands(args, "-m", "--message", "-F", "--file", "-s", "--strategy", "-X", "--strategy-option")
		if verb == "pull" && len(from) > 0 {
			from = from[1:] // the remote
		}
		for _, ref := range from {
			_, ofRemote, _ := strings.Cut(strings.TrimPrefix(ref, "refs/remotes/"), "/")
			if ofRemote == branch {
				// A branch of this clone can be named x/main.
				if _, no := git(dir, "show-ref", "--verify", "--quiet", "refs/heads/"+ref); no != nil {
					continue
				}
			}
			if ref != branch && !slices.Contains([]string{"FETCH_HEAD", "@{u}", "@{upstream}"}, ref) {
				return refuseMerge
			}
		}
	}
	return ""
}

func read(tool string, args []string) string {
	files := operands(args)
	switch tool {
	case "diff":
		if slices.Contains(args, "-q") || slices.Contains(args, "--brief") {
			return ""
		}
	case "grep", "rg":
		if tool == "rg" { // there -L follows links
			args = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "-L" })
		}
		if slices.ContainsFunc(args, quietSearch.MatchString) {
			return ""
		}
		files = operands(args, "-A", "-B", "-C", "-m", "-t", "-g", "--include", "--exclude", "--glob", "--type")
		files = files[min(1, len(files)):] // the pattern
	case "sed":
		inPlace := func(a string) bool { return strings.HasPrefix(a, "-i") || strings.HasPrefix(a, "--in-place") }
		if slices.ContainsFunc(args, inPlace) {
			return ""
		}
		files = files[min(1, len(files)):] // the program
	case "awk":
		files = files[min(1, len(files)):]
	}
	if slices.ContainsFunc(files, isSecret) {
		return refuseSecret
	}
	return ""
}

// operands drops options, and the values of the options in withValue.
func operands(args []string, withValue ...string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		switch {
		case slices.Contains(withValue, args[i]):
			i++
		case !strings.HasPrefix(args[i], "-"):
			out = append(out, args[i])
		}
	}
	return out
}
