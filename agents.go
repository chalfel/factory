package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

//go:embed agents.lua
var agentsScript string

const lookAgents = 2 * time.Second

// What an agent is doing, by what it reports to the terminal (OSC 7501).
const (
	agentWaits    = "waits for you"
	agentWorks    = "working"
	agentFinished = "finished its turn"
	agentFailed   = "failed"
	agentIdle     = "idle"
	agentEnded    = "ended"
	agentOpen     = "open" // it reports nothing
)

// The ones that need a person come first.
var agentOrder = []string{agentWaits, agentFailed, agentFinished, agentWorks, agentIdle, agentOpen, agentEnded}

// agent is a tab that factory start opened.
type agent struct {
	block, label string
	state, said  string
}

type agentsMsg struct {
	list []agent
	err  error
}

// tabPrefix starts the label of every tab of this repository.
func (r *repo) tabPrefix() string { return filepath.Base(filepath.Dir(r.gitDir)) + " " }

func readAgents() ([]agent, error) {
	out, err := rex("do", "-e", agentsScript)
	if err != nil {
		return nil, err
	}
	var list []agent
	for _, l := range lines(string(out)) {
		var tab struct {
			Block   string `json:"block"`
			Label   string `json:"label"`
			Ended   bool   `json:"ended"`
			Records []struct {
				ID    string `json:"id"`
				State string `json:"state"`
				Msg   string `json:"msg"`
			} `json:"records"`
		}
		if err := json.Unmarshal([]byte(l), &tab); err != nil {
			return nil, fmt.Errorf("rex do: %w", err)
		}
		a := agent{block: tab.Block, label: tab.Label, state: agentOpen}
		for _, r := range tab.Records {
			state := map[string]string{"blocked": agentWaits, "working": agentWorks, "done": agentFinished,
				"error": agentFailed, "idle": agentIdle}[r.State]
			// The record without an id is the program. Of the others, its own
			// tasks, only one that waits for a person matters more.
			if state != "" && (r.ID == "" && a.state != agentWaits || state == agentWaits) {
				a.state, a.said = state, r.Msg
			}
		}
		if tab.Ended {
			a.state, a.said = agentEnded, ""
		}
		list = append(list, a)
	}
	slices.SortStableFunc(list, func(x, y agent) int {
		return slices.Index(agentOrder, x.state) - slices.Index(agentOrder, y.state)
	})
	return list, nil
}

func (s *screen) watchAgents(after time.Duration) tea.Cmd {
	if !inRex() {
		return nil
	}
	return tea.Tick(after, func(time.Time) tea.Msg {
		list, err := readAgents()
		return agentsMsg{list, err}
	})
}

func (a agent) mark() string {
	switch a.state {
	case agentWaits:
		return ink("◆", warn)
	case agentWorks:
		return ink("●", accent)
	case agentFinished:
		return ink("✓", good)
	case agentFailed:
		return ink("✗", bad)
	}
	return dim("○")
}

// agentsOf are the project's agents, by the name of their work.
func (s *screen) agentsOf(p *project) (names []string, byName map[string]*agent) {
	byName = map[string]*agent{}
	for i, a := range s.agents {
		name, ours := strings.CutPrefix(a.label, p.r.tabPrefix())
		if ours && !strings.Contains(name, " ") && byName[name] == nil {
			names = append(names, name)
			byName[name] = &s.agents[i]
		}
	}
	return names, byName
}

// agentItems puts each agent in its issue, and lists the others above them.
func (s *screen) agentItems(tasks []item) []item {
	names, byName := s.agentsOf(s.project())
	for i := range tasks {
		name := workName(tasks[i].id, false)
		if a := byName[name]; a != nil {
			tasks[i].agent = a
			tasks[i].note = a.mark() + " " + a.state + dim(" · ") + tasks[i].note
			delete(byName, name)
		}
	}
	var loose []item
	for _, name := range names {
		if a := byName[name]; a != nil {
			loose = append(loose, item{key: "agent " + name, group: "Agents", mark: a.mark(), title: oneLine(name), note: a.state, agent: a})
		}
	}
	return append(loose, tasks...)
}

// agentsWaiting is how many of a project's agents wait for a person.
func (s *screen) agentsWaiting(p *project) (n int) {
	_, byName := s.agentsOf(p)
	for _, a := range byName {
		if a.state == agentWaits {
			n++
		}
	}
	return n
}

func (a *agent) detail(w int) []string {
	out := field("agent", a.mark()+" "+a.state+dim("  s goes to its tab"))
	if a.said == "" {
		return out
	}
	for i, l := range strings.Split(ansi.Wrap(oneLine(a.said), max(10, w-12), ""), "\n") {
		out = append(out, field(map[bool]string{true: "says"}[i == 0], l)...)
	}
	return out
}
