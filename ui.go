package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
)

// The screen watches for changes and reads everything only when it sees one.
const (
	lookHere     = 2 * time.Second  // files, branches and commits of this clone
	askChosen    = 5 * time.Second  // GitHub, about the project on the screen
	askOthers    = 20 * time.Second // and about the others
	askAfterFail = time.Minute
	// Checks and reviews don't always show as a change of the pull request.
	readRunning = 15 * time.Second // while a check runs
	readChosen  = time.Minute
	readOthers  = 5 * time.Minute
)

const (
	planTab = iota
	designTab
	tasksTab
	pullsTab
	inventoryTab
)

// The pages, in the order the work goes.
var tabs = [...]string{"Plan", "Design", "Tasks", "PR", "Inventory"}

// project is one repository on the screen.
type project struct {
	r       *repo
	name    string
	loading bool
	data    *loaded // nil until the first load ends
	chosen  [len(tabs)]string
	follow  string // the project that the next page starts at
	stale   bool   // GitHub changed while a load was running
	etag    string // of GitHub's last answer about changes
}

// loaded is what one load found. It is replaced whole and never changed.
type loaded struct {
	r        *repo
	mark     string // of the files and branches it was read from
	board    *board // nil without a markdown tracker
	boardErr error
	prs      []*openPull
	prsErr   error
	every    []pullRequest // open or not, for the status of the tasks
	everyErr error
	plans    []plan
	things   *inventory // nil without one
	shots    string     // the mark of the pictures; empty without any
	thingErr error
	at       time.Time // when GitHub was read
}

type screen struct {
	width, height int
	projects      []*project
	agents        []agent // of every project, the ones that wait first
	at, tab       int
	placed        bool // a person or the first load chose the tab
	reading       bool // the item has the whole width
	about         bool // reading a pull request's description, not its diff
	scroll        int
	fetched       map[string]*fetched
	asking        *openPull // waits for y to approve it
	note          string
	query         string // only what matches it is listed
	typing        bool
	link          int      // the chosen link of a thing, from 1; 0 is none
	trail         []string // the things that links led away from
	tick          int
	spinning      bool

	drawn    []string // the item on the right, drawn once and scrolled many times
	drawnKey string
	files    []int
}

// fetched is text that GitHub is asked for only when somebody opens it.
type fetched struct {
	diff    string
	doc     document
	changes []change
	walks   []walk
	err     error
	done    bool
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
	// hereMsg is what this clone looks like now.
	hereMsg struct {
		p    *project
		mark string
	}
	// thereMsg is GitHub's answer to: did a pull request change?
	thereMsg struct {
		p       *project
		etag    string
		changed bool
		err     error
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
	cmds := []tea.Cmd{again(), s.watchAgents(0)}
	for _, p := range s.projects {
		cmds = append(cmds, s.load(p, false), p.look(), p.ask(0))
	}
	return tea.Batch(cmds...)
}

func again() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return againMsg{} })
}

func (p *project) look() tea.Cmd {
	r := p.r
	return tea.Tick(lookHere, func(time.Time) tea.Msg { return hereMsg{p, r.mark()} })
}

func (p *project) ask(after time.Duration) tea.Cmd {
	r, etag := p.r, p.etag
	return tea.Tick(after, func(time.Time) tea.Msg {
		now, changed, err := r.pullsChanged(etag)
		return thereMsg{p, now, changed, err}
	})
}

// due says if what GitHub said is old enough to read it all again.
func (s *screen) due(p *project, now time.Time) bool {
	if p.data == nil {
		return false
	}
	after := readOthers
	if p == s.project() {
		after = readChosen
	}
	for _, pr := range p.data.prs {
		if pr.checks() == running {
			after = readRunning
		}
	}
	return now.Sub(p.data.at) >= after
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

// load reads a project again: only this clone, or GitHub too. One load at a
// time for each project.
func (s *screen) load(p *project, onlyHere bool) tea.Cmd {
	if p.loading {
		p.stale = p.stale || !onlyHere
		return nil
	}
	p.loading = true
	was, root, old := p.r, p.r.root, p.data
	return tea.Batch(s.spin(), func() tea.Msg {
		d := &loaded{at: time.Now()}
		r, err := openRepo(root) // the config may have changed
		if err != nil {
			d.r = was
			d.mark, d.boardErr, d.prsErr = d.r.mark(), err, err
			return loadedMsg{p, d}
		}
		inputs, cfg, thingErr := inventoryInputs(r)
		d.thingErr = thingErr
		// Before reading: a change made meanwhile is then seen as one.
		d.r, d.mark, d.shots = r, r.mark(), r.shotsMark()
		every := func() ([]pullRequest, error) {
			d.every, d.everyErr = r.everyPull()
			return d.every, d.everyErr
		}
		var wait sync.WaitGroup
		if onlyHere && old != nil {
			d.prs, d.prsErr, d.at = old.prs, old.prsErr, old.at
			if old.board != nil {
				every = func() ([]pullRequest, error) {
					d.every, d.everyErr = old.every, old.everyErr
					return d.every, d.everyErr
				}
			}
		} else {
			wait.Go(func() { d.prs, d.prsErr = openPulls(r) })
		}
		if cfg != nil {
			wait.Go(func() { d.things, d.thingErr = readInventory(inputs, cfg) })
		}
		if r.cfg.Tracker.Kind == "markdown" {
			d.board, d.boardErr = readBoard(r, every)
		}
		wait.Wait()
		if d.board != nil {
			d.plans = plans(r, d.board, d.prs)
		}
		return loadedMsg{p, d}
	})
}

func (s *screen) project() *project { return s.projects[s.at] }

func (s *screen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.resize(msg.Width, msg.Height)
	case spinMsg:
		s.spinning = false
		s.tick++
		if s.busy() {
			return s, s.spin()
		}
	case againMsg:
		cmds := []tea.Cmd{again()}
		for _, p := range s.projects {
			if !p.loading && s.due(p, time.Now()) {
				cmds = append(cmds, s.load(p, false))
			}
		}
		return s, tea.Batch(cmds...)
	case agentsMsg:
		// Rex may be restarting: what was known stays until it answers.
		if msg.err == nil && !slices.Equal(s.agents, msg.list) {
			before := s.item()
			s.agents, s.drawnKey = msg.list, ""
			if now := s.item(); before != nil && (now == nil || now.key != before.key) {
				s.open(false)
			}
		}
		return s, s.watchAgents(lookAgents)
	case hereMsg:
		p := msg.p
		if !p.loading && p.data != nil && p.data.mark != msg.mark {
			return s, tea.Batch(p.look(), s.load(p, true))
		}
		return s, p.look()
	case thereMsg:
		p := msg.p
		next := askOthers
		if p == s.project() {
			next = askChosen
		}
		if msg.err != nil {
			return s, p.ask(askAfterFail) // the slow reading goes on
		}
		first := p.etag == ""
		p.etag = msg.etag
		if msg.changed && !first {
			return s, tea.Batch(p.ask(next), s.load(p, false))
		}
		return s, p.ask(next)
	case loadedMsg:
		before := s.item()
		msg.p.loading, msg.p.data, msg.p.r = false, msg.data, msg.data.r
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
		if msg.p.stale {
			msg.p.stale = false
			return s, tea.Batch(s.fetch(), s.load(msg.p, false))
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
		return s, s.load(msg.p, false)
	case editedMsg:
		if msg.err != nil {
			s.note = "The editor failed: " + msg.err.Error()
		}
		return s, s.load(msg.p, true)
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
	r := p.r
	if pull := s.asking; pull != nil {
		s.asking = nil
		if key != "y" {
			s.note = "Not approved"
			return nil
		}
		s.note = fmt.Sprintf("Approving #%d…", pull.Number)
		return func() tea.Msg { return approvedMsg{p, pull, approve(r, pull)} }
	}
	s.note = ""
	if s.typing {
		return s.search(key)
	}
	item := s.item()
	if item != nil {
		p.chosen[s.tab] = item.key // a refresh may put another one first
	}
	switch key {
	case "q", "ctrl+c":
		return tea.Quit
	case "esc":
		switch {
		case len(s.trail) > 0:
			last := len(s.trail) - 1
			p.chosen[s.tab] = s.trail[last]
			s.trail = s.trail[:last]
			s.open(s.reading)
		case s.reading:
			s.open(false)
		case s.query != "":
			s.query = ""
		}
	case "enter":
		if item != nil && item.thing != nil && s.link > 0 {
			s.trail = append(s.trail, item.key)
			p.chosen[s.tab] = item.thing.links()[s.link-1]
			s.query = "" // it may not match
			s.open(s.reading)
		} else if item != nil && !s.reading {
			s.open(true)
		}
	case "/":
		s.typing = true
		s.open(false)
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
			s.query, s.trail = "", nil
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
		return s.load(p, false)
	case "d":
		if item != nil && item.pull != nil && s.tab == pullsTab {
			s.about = !s.about
			s.scroll = 0
		}
	case "n", "N":
		if item != nil && item.thing != nil {
			s.pick(item.thing, key == "n")
			return nil
		}
		s.jump(key == "n")
	case "s":
		if item != nil && item.agent != nil && item.agent.state != agentEnded {
			tab := *item.agent
			return func() tea.Msg {
				if _, err := rex("block", "focus", tab.block); err != nil {
					return noteMsg("Could not go to it: " + err.Error())
				}
				return noteMsg("Went to " + tab.label)
			}
		}
		if item != nil && item.issue != nil && s.tab == tasksTab {
			id := item.issue.id
			if item.issue.status == done || item.issue.status == canceled {
				s.note = id + " is " + item.issue.status
				return nil
			}
			s.note = "Starting " + id + "…"
			return func() tea.Msg {
				tab, err := start(r, r.root, id)
				if err == nil && tab.already {
					_, err = rex("block", "focus", tab.block)
				}
				if err != nil {
					return noteMsg("Could not start " + id + ": " + err.Error())
				}
				if tab.already {
					return noteMsg(id + " was already open")
				}
				return noteMsg("Started " + id + " in its own tab")
			}
		}
	case "p":
		// From a task or a plan to the pull request that carries it.
		if item != nil && item.pull != nil && s.tab != pullsTab {
			s.tab = pullsTab
			p.follow = item.project
			p.chosen[pullsTab] = pullKey(item.pull)
			s.open(false)
			return s.fetch()
		}
	case "o":
		if item != nil && item.pull != nil {
			n := fmt.Sprint(item.pull.Number)
			return func() tea.Msg {
				if _, err := r.gh("pr", "view", n, "--web"); err != nil {
					return noteMsg("Could not open the browser: " + err.Error())
				}
				return noteMsg("Opened #" + n + " in the browser")
			}
		}
	case "v":
		if walks := s.walks(item); len(walks) > 0 {
			return func() tea.Msg {
				file, err := writeShotsPage(r, item.key, walks)
				if err != nil {
					return noteMsg("Could not write the page: " + err.Error())
				}
				if err := openInBrowser(file); err != nil {
					return noteMsg("Open it in a browser: " + file)
				}
				return noteMsg("Opened the pictures of " + item.key + " in the browser")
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
func (s *screen) open(reading bool) { s.reading, s.about, s.scroll, s.link = reading, false, 0, 0 }

// search takes what is typed after a slash.
func (s *screen) search(key string) tea.Cmd {
	switch key {
	case "ctrl+c":
		return tea.Quit
	case "enter":
		s.typing = false
	case "esc":
		s.typing, s.query = false, ""
	case "up", "down":
		return s.move(map[string]int{"up": -1, "down": 1}[key])
	case "backspace":
		if r := []rune(s.query); len(r) > 0 {
			s.query = string(r[:len(r)-1])
		}
	case "space":
		s.query += " "
	default:
		if len([]rune(key)) == 1 {
			s.query += key
		}
	}
	s.open(false)
	s.trail = nil
	return s.fetch()
}

// pick goes to the next link of a thing, or to the one before, and shows it.
func (s *screen) pick(t *thing, next bool) {
	n := len(t.links())
	if n == 0 {
		return
	}
	if next {
		s.link = s.link%n + 1
	} else if s.link--; s.link < 1 {
		s.link = n
	}
	s.detail()
	if at := s.files[s.link-1]; at < s.scroll || at >= s.scroll+s.room() {
		s.scroll = 0
		s.scrollBy(at - s.room()/2)
	}
}

// turn goes to another page, and stays with the same project if it is there.
func (s *screen) turn(by int) tea.Cmd {
	p := s.project()
	if it := s.item(); it != nil && p.follow == "" {
		p.follow = it.project
	}
	s.query, s.trail = "", nil
	s.tab = (s.tab + by + len(tabs)) % len(tabs)
	s.placed = true
	if it := s.item(); it != nil && p.follow != "" && it.project != p.follow {
		for _, x := range s.items() {
			if x.project == p.follow {
				p.chosen[s.tab] = x.key
				break
			}
		}
	}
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
	it := items[max(0, min(at, len(items)-1))]
	s.project().chosen[s.tab] = it.key
	if it.thing == nil {
		s.project().follow = it.project
	}
	s.trail = nil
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
	if item == nil || item.fetch == "" {
		return nil
	}
	var cmds []tea.Cmd
	get := func(key string, read func(*fetched)) {
		if s.fetched[key] == nil {
			s.fetched[key] = &fetched{}
			cmds = append(cmds, s.spin(), func() tea.Msg {
				var f fetched
				read(&f)
				return fetchedMsg{key, f}
			})
		}
	}
	if item.plan != nil {
		get(item.fetch, func(f *fetched) { f.doc, f.err = proposedText(r, *item.plan) })
		return tea.Batch(cmds...)
	}
	get(item.fetch, func(f *fetched) { f.diff, f.err = pullDiff(r, item.pull) })
	if s.project().data.things != nil {
		get(item.fetch+changesKey, func(f *fetched) { f.changes, f.err = pullChanges(r, item.pull) })
	}
	if shots := s.project().data.shots; shots != "" {
		get(item.fetch+shotsKey+shots, func(f *fetched) { f.walks, f.err = pullWalks(r, item.pull) })
	}
	return tea.Batch(cmds...)
}
