package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
)

const refreshEvery = time.Minute

const (
	plansTab = iota
	tasksTab
	pullsTab
)

var tabs = []string{"Plans", "Tasks", "Pull requests"}

// project is one repository on the screen.
type project struct {
	r       *repo
	name    string
	loading bool
	data    *loaded // nil until the first load ends
	chosen  [3]string
}

// loaded is what one load found. It is replaced whole and never changed.
type loaded struct {
	board    *board // nil without a markdown tracker
	boardErr error
	prs      []*openPull
	prsErr   error
	plans    []plan
	at       time.Time
}

type screen struct {
	width, height int
	projects      []*project
	at, tab       int
	placed        bool // a person or the first load chose the tab
	reading       bool // the item has the whole width
	about         bool // reading a pull request's description, not its diff
	scroll        int
	fetched       map[string]*fetched
	asking        *openPull // waits for y to approve it
	note          string
	tick          int
	spinning      bool

	drawn    []string // the item on the right, drawn once and scrolled many times
	drawnKey string
	files    []int
}

// fetched is text that GitHub is asked for only when somebody opens it.
type fetched struct {
	diff string
	doc  document
	err  error
	done bool
}

type (
	loadedMsg struct {
		p    *project
		data *loaded
	}
	fetchedMsg struct {
		key  string
		text fetched
	}
	approvedMsg struct {
		p    *project
		pull *openPull
		err  error
	}
	editedMsg struct {
		p   *project
		err error
	}
	noteMsg  string
	spinMsg  struct{}
	againMsg struct{}
)

func ui(folders []string) error {
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		return errors.New("ui needs a terminal; factory issues prints the tasks")
	}
	s, err := newScreen(folders)
	if err != nil {
		return err
	}
	_, err = tea.NewProgram(s).Run()
	return err
}

func newScreen(folders []string) (*screen, error) {
	if len(folders) == 0 {
		folders = []string{"."}
	}
	s := &screen{fetched: map[string]*fetched{}}
	seen := map[string]bool{}
	for _, f := range folders {
		r, err := openRepo(f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		if !seen[r.root] {
			seen[r.root] = true
			s.projects = append(s.projects, &project{r: r, name: filepath.Base(r.root)})
		}
	}
	return s, nil
}

func (s *screen) Init() tea.Cmd {
	cmds := []tea.Cmd{again()}
	for _, p := range s.projects {
		cmds = append(cmds, s.load(p))
	}
	return tea.Batch(cmds...)
}

func again() tea.Cmd {
	return tea.Tick(refreshEvery, func(time.Time) tea.Msg { return againMsg{} })
}

func (s *screen) spin() tea.Cmd {
	if s.spinning {
		return nil
	}
	s.spinning = true
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return spinMsg{} })
}

func (s *screen) busy() bool {
	for _, p := range s.projects {
		if p.loading {
			return true
		}
	}
	for _, f := range s.fetched {
		if !f.done {
			return true
		}
	}
	return false
}

// load reads everything again. One load at a time for each project.
func (s *screen) load(p *project) tea.Cmd {
	if p.loading {
		return nil
	}
	p.loading = true
	root := p.r.root
	return tea.Batch(s.spin(), func() tea.Msg {
		d := &loaded{}
		r, err := openRepo(root) // the config may have changed
		if err != nil {
			d.boardErr, d.prsErr, d.at = err, err, time.Now()
			return loadedMsg{p, d}
		}
		var wait sync.WaitGroup
		wait.Go(func() { d.prs, d.prsErr = openPulls(r) })
		if r.cfg.Tracker.Kind == "markdown" {
			d.board, d.boardErr = openBoard(r)
		}
		wait.Wait()
		if d.board != nil {
			d.plans = plans(r, d.board, d.prs)
		}
		d.at = time.Now()
		return loadedMsg{p, d}
	})
}

func (s *screen) project() *project { return s.projects[s.at] }

func (s *screen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.width, s.height = msg.Width, msg.Height
	case spinMsg:
		s.spinning = false
		s.tick++
		if s.busy() {
			return s, s.spin()
		}
	case againMsg:
		return s, tea.Batch(again(), s.load(s.project()))
	case loadedMsg:
		before := s.item()
		msg.p.loading, msg.p.data = false, msg.data
		s.drawnKey = ""
		if now := s.item(); before != nil && (now == nil || now.key != before.key) {
			s.open(false) // it is gone: don't put another one under the reader's eyes
			s.asking = nil
		}
		if msg.p == s.project() && !s.placed {
			s.placed = true
			if msg.data.board == nil && msg.data.boardErr == nil {
				s.tab = pullsTab // the only page with something to show
			}
		}
		return s, s.fetch()
	case fetchedMsg:
		msg.text.done = true
		s.fetched[msg.key] = &msg.text
		s.drawnKey = ""
	case approvedMsg:
		if msg.err != nil {
			s.note = "Not approved: " + msg.err.Error()
		} else {
			s.note = fmt.Sprintf("Approved #%d", msg.pull.Number)
		}
		return s, s.load(msg.p)
	case editedMsg:
		if msg.err != nil {
			s.note = "The editor failed: " + msg.err.Error()
		}
		return s, s.load(msg.p)
	case noteMsg:
		s.note = string(msg)
	case tea.MouseWheelMsg:
		if msg.Button == tea.MouseWheelUp {
			s.scrollBy(-3)
		} else if msg.Button == tea.MouseWheelDown {
			s.scrollBy(3)
		}
	case tea.KeyPressMsg:
		return s, s.press(msg.String())
	}
	return s, nil
}

func (s *screen) press(key string) tea.Cmd {
	p := s.project()
	if pull := s.asking; pull != nil {
		s.asking = nil
		if key != "y" {
			s.note = "Not approved"
			return nil
		}
		s.note = fmt.Sprintf("Approving #%d…", pull.Number)
		return func() tea.Msg { return approvedMsg{p, pull, approve(p.r, pull)} }
	}
	s.note = ""
	item := s.item()
	if item != nil {
		p.chosen[s.tab] = item.key // a refresh may put another one first
	}
	switch key {
	case "q", "ctrl+c":
		return tea.Quit
	case "esc":
		if s.reading {
			s.open(false)
		}
	case "enter":
		if item != nil && !s.reading {
			s.open(true)
		}
	case "up", "k":
		return s.move(-1)
	case "down", "j":
		return s.move(1)
	case "home", "g":
		if s.reading {
			s.scroll = 0
			return nil
		}
		return s.choose(0)
	case "end", "G":
		if s.reading {
			s.scrollBy(1 << 30)
			return nil
		}
		return s.choose(1 << 30)
	case "space", "pgdown", "ctrl+d":
		s.scrollBy(s.room() - 2)
	case "b", "pgup", "ctrl+u":
		s.scrollBy(2 - s.room())
	case "right", "l", "tab":
		return s.turn(1)
	case "left", "h", "shift+tab":
		return s.turn(-1)
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if n := int(key[0] - '1'); n < len(s.projects) && n != s.at {
			s.at, s.placed = n, true
			s.open(false)
			return s.fetch()
		}
	case "r":
		// What failed is asked for again too.
		for k, f := range s.fetched {
			if f.done && f.err != nil {
				delete(s.fetched, k)
			}
		}
		return s.load(p)
	case "d":
		if item != nil && item.pull != nil && s.tab == pullsTab {
			s.about = !s.about
			s.scroll = 0
		}
	case "n", "N":
		s.jump(key == "n")
	case "p":
		// From a task or a plan to the pull request that carries it.
		if item != nil && item.pull != nil && s.tab != pullsTab {
			s.tab = pullsTab
			p.chosen[pullsTab] = pullKey(item.pull)
			s.open(false)
			return s.fetch()
		}
	case "o":
		if item != nil && item.pull != nil {
			n := fmt.Sprint(item.pull.Number)
			return func() tea.Msg {
				if _, err := p.r.gh("pr", "view", n, "--web"); err != nil {
					return noteMsg("Could not open the browser: " + err.Error())
				}
				return noteMsg("Opened #" + n + " in the browser")
			}
		}
	case "e":
		if item != nil && item.file != "" {
			// EDITOR may hold arguments, as in "code --wait".
			cmd := exec.Command("sh", "-c", `eval "${VISUAL:-${EDITOR:-vi}}" '"$1"'`, "sh", filepath.Join(p.r.root, item.file))
			cmd.Dir = p.r.root
			return tea.ExecProcess(cmd, func(err error) tea.Msg { return editedMsg{p, err} })
		}
	case "a":
		switch {
		case item == nil || item.pull == nil || s.tab != pullsTab:
		case item.pull.Draft:
			s.note = "A draft can't be approved yet"
		case item.pull.Review == "APPROVED":
			s.note = "Already approved"
		default:
			s.asking = item.pull
		}
	}
	return nil
}

// open starts an item from its top, with the whole width or beside the list.
func (s *screen) open(reading bool) { s.reading, s.about, s.scroll = reading, false, 0 }

func (s *screen) turn(by int) tea.Cmd {
	s.tab = (s.tab + by + len(tabs)) % len(tabs)
	s.placed = true
	s.open(false)
	return s.fetch()
}

// move goes along the list, or through the text when it has the whole width.
func (s *screen) move(by int) tea.Cmd {
	if s.reading {
		s.scrollBy(by)
		return nil
	}
	_, at := s.selected()
	return s.choose(at + by)
}

func (s *screen) choose(at int) tea.Cmd {
	items := s.items()
	if len(items) == 0 {
		return nil
	}
	s.project().chosen[s.tab] = items[max(0, min(at, len(items)-1))].key
	s.open(false)
	return s.fetch()
}

func (s *screen) scrollBy(n int) {
	lines := s.detail()
	s.scroll = max(0, min(s.scroll+n, len(lines)-s.room()))
}

// jump goes to the next file of a diff, or back to the one before.
func (s *screen) jump(next bool) {
	s.detail()
	to := s.scroll
	for _, f := range s.files {
		if next && f > s.scroll {
			to = f
			break
		}
		if !next && f < s.scroll {
			to = f
		}
	}
	s.scroll = 0
	s.scrollBy(to)
}

// fetch asks GitHub for what the chosen item needs and nobody has read yet.
func (s *screen) fetch() tea.Cmd {
	item, r := s.item(), s.project().r
	if item == nil || item.fetch == "" || s.fetched[item.fetch] != nil {
		return nil
	}
	key := item.fetch
	s.fetched[key] = &fetched{}
	return tea.Batch(s.spin(), func() tea.Msg {
		var f fetched
		if item.plan != nil {
			f.doc, f.err = proposedText(r, *item.plan)
		} else {
			f.diff, f.err = pullDiff(r, item.pull)
		}
		return fetchedMsg{key, f}
	})
}
