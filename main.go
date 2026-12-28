// Factory is the deterministic half of a self-improving software factory.
// The skills under skills/ hold the half that needs judgment.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
)

const usage = `factory: build one verified pull request per issue, and improve the repository from its own mistakes

  factory ui [folder]...           plans, designs, tasks, pull requests and inventory
  factory skills [--check]         write the skills for you: /factory, /inventory,
                                   /journeys and /setup-factory
  factory install [--check]        write hooks and config into this repository
  factory hooks                    turn on the git hooks in this clone; install does it too
  factory guard '<command>'        exit 2 and a reason if an agent may not run it
  factory guard --file <path>      the same for reading a file
  factory guard --hook             read a Claude Code or Codex PreToolUse event on stdin
  factory pre-push                 the git pre-push rule; reads git's ref lines on stdin
  factory watch -- <check>         run the check; record what failed
  factory rex                      put the factory's actions and keys in the Rex terminal
  factory start <issue|plan|"request">
                                   in Rex, give it to an agent in a tab of its own
  factory issues [--all]           the markdown tracker, with the status git shows
  factory issues next [owner]      the most important issue that can start now, of that owner if given
  factory issues new "<title>" [key=value]...
                                   write the next issue's file
  factory issues check             what breaks the format or the Linear Method
  factory milestone <name>         record, once, that a milestone was delivered
  factory due [--json]             which improvement is due, and why
  factory prove --test <path>... -- <command>
                                   the command must fail on the base with the new
                                   test, and pass on HEAD
  factory map                      user-facing surfaces missing from the feature map
  factory inventory                what the software has, and what lacks an explanation
  factory inventory diff [<base> [<commit>]]
                                   what the work changes in it, and who depends on that
  factory shots <folder>           keep <journey>/<step>.png as what this commit looks like
  factory shots                    what the work changes in those pictures
  factory run [--dry-run]          if something is due, give it to the agent

Events stay in the git directory: every worktree shares them, nothing is committed.
`

// exit is an error that only carries the code the process ends with.
type exit int

func (e exit) Error() string { return fmt.Sprintf("exit %d", int(e)) }

func main() {
	err := dispatch(os.Args[1:], os.Stdin, os.Stdout)
	var code exit
	switch {
	case err == nil:
	case errors.As(err, &code):
		os.Exit(int(code))
	default:
		fmt.Fprintln(os.Stderr, "factory:", err)
		os.Exit(1)
	}
}

func dispatch(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(out, usage)
		return nil
	}
	name, args := args[0], args[1:]
	switch name {
	case "guard":
		return guard(args, in)
	case "pre-push":
		return prePush(in)
	case "ui":
		return ui(args)
	case "rex":
		return installRex(out)
	case "skills":
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		return installSkills(home, slices.Contains(args, "--check"), out)
	}

	r, err := openRepo(".")
	if err != nil {
		return err
	}
	// Interrupted, prove and run still stop what they started and clean up.
	stops := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // nohup asks to survive it
		stops = append(stops, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), stops...)
	defer stop()
	switch name {
	case "install":
		return install(r, slices.Contains(args, "--check"), out)
	case "hooks":
		_, err := gitHooks(r, false, out)
		return err
	case "watch":
		_, command, err := cut(args)
		if err != nil {
			return err
		}
		return watch(r, command, out)
	case "milestone":
		if len(args) != 1 {
			return errors.New("usage: factory milestone <name>")
		}
		log, err := r.events()
		if err != nil {
			return err
		}
		if delivered(log, args[0]) {
			return nil
		}
		return r.record(event{Kind: "milestone", Name: args[0]})
	case "start":
		return startCommand(r, args, out)
	case "issues":
		return issues(r, args, out)
	case "due":
		log, err := r.signals()
		if err != nil {
			return err
		}
		due := decide(r.cfg, log, pullRequests(r))
		if slices.Contains(args, "--json") {
			return json.NewEncoder(out).Encode(due)
		}
		if len(due) == 0 {
			fmt.Fprintln(out, "nothing is due")
		}
		for _, d := range due {
			fmt.Fprintf(out, "%s: %s\n", d.Job, d.Why)
		}
		return nil
	case "prove":
		flags, command, err := cut(args)
		if err != nil {
			return err
		}
		var tests []string
		for i := 0; i < len(flags); i += 2 {
			if flags[i] != "--test" || i+1 == len(flags) {
				return errors.New("usage: factory prove --test <path>... -- <command>")
			}
			tests = append(tests, flags[i+1])
		}
		if len(tests) == 0 {
			return errors.New("prove needs the new test: --test <path>")
		}
		return prove(ctx, r, tests, command, out)
	case "inventory":
		return inventoryCommand(r, args, out)
	case "shots":
		return shotsCommand(r, args, out)
	case "map":
		return featureMap(r, out)
	case "run":
		return run(ctx, r, slices.Contains(args, "--dry-run"), out)
	}
	return fmt.Errorf("unknown command %q; see factory help", name)
}

func cut(args []string) (flags, command []string, err error) {
	i := slices.Index(args, "--")
	if i < 0 || i == len(args)-1 {
		return nil, nil, errors.New("put the command after --, as in: factory watch -- make check")
	}
	return args[:i], args[i+1:], nil
}

func lines(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == '\n' })
}
