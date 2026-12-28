package main

import (
	"cmp"
	"fmt"
	"image/color"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	sideWidth = 24
	smallest  = 32
	lowest    = 8
	splitFrom = 96 // narrower, the item goes under the list
	stackFrom = 18 // with fewer lines, the list and the item take turns
	tallFrom  = 20 // lower, the header and the blank lines go
)

// item is one row of a list, and what opens beside it.
type item struct {
	key, group  string
	mark        string
	id          string // before the title, quieter
	title, note string
	project     string // the one it belongs to
	end         string
	file        string // in this checkout, so it can be edited
	fetch       string // the key of the text it needs from GitHub
	plan        *plan
	issue       *issue
	thing       *thing
	pull        *openPull
	agent       *agent // that works on it
}

// changesKey is added to a pull request's, for what it does to the inventory.
const changesKey = "\ninventory"

// shotsKey, with the mark of the pictures, is added for the journeys.
const shotsKey = "\nshots"

func pullKey(p *openPull) string { return "#" + strconv.Itoa(p.Number) }

func (s *screen) items() []item {
	list := s.all()
	if s.query == "" {
		return list
	}
	want := strings.ToLower(s.query)
	return slices.DeleteFunc(list, func(i item) bool {
		return !strings.Contains(strings.ToLower(i.key+" "+i.title), want)
	})
}

func (s *screen) all() []item {
	d := s.project().data
	if d == nil {
		return nil
	}
	switch s.tab {
	case planTab, designTab:
		return d.planItems(s.tab == designTab, s.project(), s.fetched)
	case tasksTab:
		return s.agentItems(d.taskItems())
	case inventoryTab:
		return d.thingItems()
	}
	return d.pullItems(s.project())
}

func (d *loaded) planItems(designs bool, p *project, texts map[string]*fetched) (list []item) {
	for _, x := range d.plans {
		if designs != (x.kind == "design") {
			continue
		}
		it := item{key: x.file, title: oneLine(x.title()), plan: &x, pull: x.pull}
		if x.kind != "initiative" {
			it.project = x.key
		}
		switch {
		case x.pull != nil:
			it.group, it.mark = "Proposed", ink("!", warn)
			it.note = fmt.Sprintf("%s · #%d by %s", x.kind, x.pull.Number, oneLine(x.pull.Author.Login))
			it.fetch = strings.Join([]string{p.r.root, x.pull.Commit, x.file}, "\n")
			if f := texts[it.fetch]; f != nil && f.doc.heading() != "" {
				it.title = oneLine(f.doc.heading())
			}
		case x.kind != "initiative":
			of := d.board.issuesOf(x.key)
			finished := count(of, done)
			it.group, it.mark, it.file = "Projects", ink("■", accent), x.file
			if designs {
				it.group = "Designs"
			}
			it.note = "no tasks yet"
			if len(of) > 0 {
				it.note = fmt.Sprintf("%d of %d done", finished, len(of))
				if finished == len(of) {
					it.mark = ink("✓", good)
				}
			}
			if x.meta["target"] != "" {
				it.note += " · until " + oneLine(x.meta["target"])
			}
		default:
			it.group, it.mark, it.file = "Initiatives", ink("◆", accent), x.file
			it.note = oneLine(cmp.Or(x.meta["owner"], "no owner"))
		}
		if x.pull == nil && !x.accepted {
			it.end = ink("not in the trunk", warn)
		}
		list = append(list, it)
	}
	return list
}

func count(list []*issue, status string) (n int) {
	for _, i := range list {
		if i.status == status {
			n++
		}
	}
	return n
}

var statusOrder = []string{inReview, inProgress, todo, triage, backlog, done, canceled}

func statusMark(status string) string {
	switch status {
	case inReview:
		return ink("◉", accent)
	case inProgress:
		return ink("◐", warn)
	case done:
		return ink("✓", good)
	case canceled:
		return dim("✗")
	}
	return dim("○")
}

func (d *loaded) taskItems() (list []item) {
	if d.board == nil {
		return nil
	}
	sorted := slices.Clone(d.board.issues)
	slices.SortStableFunc(sorted, func(x, y *issue) int {
		return cmp.Or(cmp.Compare(slices.Index(statusOrder, x.status), slices.Index(statusOrder, y.status)), cmp.Compare(rank(x), rank(y)))
	})
	for _, i := range sorted {
		note := []string{cmp.Or(oneLine(i.meta["owner"]), "no owner")}
		if v := i.meta["priority"]; v != "" {
			note = append(note, oneLine(v))
		}
		if c := d.board.cycle(i); c > 0 {
			note = append(note, fmt.Sprintf("cycle %d", c))
		}
		it := item{key: i.id, group: strings.ToUpper(i.status[:min(1, len(i.status))]) + i.status[min(1, len(i.status)):], mark: statusMark(i.status),
			id: i.id, title: oneLine(cmp.Or(i.title, "without a title")), file: i.file, issue: i, pull: pullOf(i, d.prs), project: i.meta["project"]}
		it.group = oneLine(cmp.Or(it.group, "No status"))
		if it.pull != nil {
			it.end = dim(pullKey(it.pull))
		}
		it.note = strings.Join(note, " · ")
		list = append(list, it)
	}
	return list
}

func (d *loaded) thingItems() (list []item) {
	if d.things == nil {
		return nil
	}
	known, unknown := dim("·"), ink("!", warn)
	for _, first := range []bool{true, false} { // journeys are where to start
		for _, x := range d.things.things {
			if (x.kind == "journey") != first {
				continue
			}
			it := item{key: x.key(), group: x.kind, mark: known, title: oneLine(x.name), file: cmp.Or(x.doc, x.file), thing: x}
			if x.gone || x.text == "" && x.about == "" {
				it.mark = unknown
			}
			list = append(list, it)
		}
	}
	return list
}

func (p openPull) state() (mark, words string, c color.Color) {
	switch {
	case p.Draft:
		return "◌", "draft", faint
	case p.checks() == failed:
		return "✗", "checks failed", bad
	case p.Review == "CHANGES_REQUESTED":
		return "✗", "changes requested", bad
	case p.checks() == running:
		return "◐", "checks running", warn
	case p.Review == "APPROVED":
		return "✓", "approved", good
	}
	return "!", "to review", warn
}

func (d *loaded) pullItems(p *project) (list []item) {
	for _, x := range stacks(d.prs) {
		mark, words, c := x.state()
		up := ""
		if x.depth > 0 {
			up = strings.Repeat("  ", min(x.depth, 6)-1) + "└ "
		}
		list = append(list, item{key: pullKey(x.openPull), mark: ink(mark, c), pull: x.openPull, project: d.projectOf(x.openPull),
			id: up + pullKey(x.openPull), title: oneLine(x.Title),
			note:  strings.Repeat(" ", len([]rune(up))) + words + " · " + oneLine(x.Author.Login),
			end:   ink(fmt.Sprintf("+%d", x.Additions), good) + " " + ink(fmt.Sprintf("−%d", x.Deletions), bad),
			fetch: p.r.root + "\n" + x.Commit + "\n" + pullKey(x.openPull)})
	}
	return list
}

// selected is the chosen item, or the first when that one is gone.
func (s *screen) selected() (*item, int) {
	items := s.items()
	if len(items) == 0 {
		return nil, 0
	}
	at := max(0, slices.IndexFunc(items, func(i item) bool { return i.key == s.project().chosen[s.tab] }))
	return &items[at], at
}

func (s *screen) item() *item {
	i, _ := s.selected()
	return i
}

func (s *screen) side() int {
	if len(s.projects) > 1 && s.width >= 80 {
		return sideWidth
	}
	return 0
}

func (s *screen) main() int  { return s.width - 4 - s.side() }
func (s *screen) wide() bool { return s.main() >= splitFrom }

// space is the lines of a page. Around them are the tabs, their rule, the
// warning and the footer, and in a tall window the header and two blanks.
func (s *screen) space() int {
	if s.height < tallFrom {
		return max(1, s.height-4)
	}
	return s.height - 7
}

// stacked says if the item is under the list, and not beside it.
func (s *screen) stacked() bool { return !s.reading && !s.wide() && s.space() >= stackFrom }

func (s *screen) listHeight() int {
	if s.stacked() {
		return s.space() * 2 / 5
	}
	return s.space()
}

// room is the lines that the item has.
func (s *screen) room() int {
	if s.stacked() {
		return s.space() - s.listHeight() - 1
	}
	return s.space()
}

// resize keeps the same part of the text in sight, though its lines change.
func (s *screen) resize(width, height int) {
	before, middle := 0, s.scroll+s.room()/2
	if s.scroll > 0 {
		before = len(s.detail())
	}
	s.width, s.height = width, height
	if before > 0 {
		s.scroll = middle*len(s.detail())/before - s.room()/2
		s.scrollBy(0)
	}
}

func (s *screen) listWidth() int {
	if s.wide() {
		return min(56, s.main()*2/5)
	}
	return s.main()
}

func (s *screen) detailWidth() int {
	if s.reading || !s.wide() {
		return s.main()
	}
	return s.main() - s.listWidth() - 3
}

func (s *screen) spinner() string {
	frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	return ink(string(frames[s.tick%len(frames)]), accent)
}

// detail is the chosen item, drawn for the width it has now.
func (s *screen) detail() []string {
	it := s.item()
	if it == nil {
		return nil
	}
	w := s.detailWidth()
	waits := it.fetch != "" && s.fetched[it.fetch] != nil && !s.fetched[it.fetch].done
	key := fmt.Sprint(s.at, s.tab, it.key, w, s.reading, s.about, s.link)
	if key == s.drawnKey && !waits {
		return s.drawn
	}
	s.files = nil
	switch {
	case it.issue == nil && it.agent != nil:
		s.drawn = it.agent.detail(w)
	case it.issue != nil:
		s.drawn = s.taskDetail(it, w)
	case it.thing != nil:
		s.drawn = s.thingDetail(it.thing, w)
	case it.plan != nil:
		s.drawn = s.planDetail(it, w)
	default:
		s.drawn = s.pullDetail(it, w)
	}
	s.drawnKey = key
	return s.drawn
}

// late draws text that came from GitHub, or says why it is not here.
func (s *screen) late(key string, w int, draw func(*fetched) []string) []string {
	f := s.fetched[key]
	switch {
	case f == nil || !f.done:
		return []string{s.spinner() + dim(" Reading from GitHub…")}
	case f.err != nil:
		return []string{ink("✗ ", bad) + cutTo(f.err.Error(), w-2), dim("r tries again")}
	}
	return draw(f)
}

func about(d document) (out []string) {
	for _, k := range []string{"initiative", "lead", "owner", "members", "start", "target"} {
		out = append(out, field(k, oneLine(strings.Trim(d.meta[k], "[]")))...)
	}
	return out
}

func (s *screen) planDetail(it *item, w int) []string {
	p, d := it.plan, s.project().data
	if p.pull != nil {
		out := []string{pill("Proposed", warn) + dim(fmt.Sprintf("  in #%d, p opens it", p.pull.Number)), ""}
		return append(out, s.late(it.fetch, w, func(f *fetched) []string {
			head := about(f.doc)
			if len(head) > 0 {
				head = append(head, "")
			}
			return append(head, markdown(f.doc.text, w)...)
		})...)
	}
	out := about(p.document)
	if of := d.board.issuesOf(p.key); p.kind == "project" && len(of) > 0 {
		finished := count(of, done)
		out = append(out, field("progress", gauge(finished, len(of), min(30, w-24), good)+dim(fmt.Sprintf(" %d of %d", finished, len(of))))...)
	}
	if len(out) > 0 {
		out = append(out, "")
	}
	out = append(out, markdown(p.text, w)...)
	if of := d.board.issuesOf(p.key); p.kind == "project" && len(of) > 0 {
		out = append(out, "", bold(ink("Tasks", accent)))
		for _, i := range of {
			out = append(out, ends(statusMark(i.status)+" "+dim(i.id)+" "+oneLine(i.title), " "+dim(oneLine(i.status)), w))
		}
	}
	return out
}

func (s *screen) taskDetail(it *item, w int) []string {
	i, d := it.issue, s.project().data
	out := field("status", statusMark(i.status)+" "+oneLine(i.status))
	if it.agent != nil {
		out = append(out, it.agent.detail(w)...)
	}
	for _, k := range []string{"priority", "owner", "project", "milestone", "parent"} {
		out = append(out, field(k, oneLine(i.meta[k]))...)
	}
	if c := d.board.cycle(i); c > 0 {
		out = append(out, field("cycle", strconv.Itoa(c))...)
	}
	for _, id := range i.list("blocked_by") {
		words := ink("not found", bad)
		if by := d.board.byID[id]; by != nil {
			words = statusMark(by.status) + " " + oneLine(by.title)
		}
		out = append(out, field("blocked by", oneLine(id)+" "+words)...)
	}
	out = append(out, field("branch", oneLine(i.branch))...)
	if it.pull != nil {
		mark, words, c := it.pull.state()
		out = append(out, field("pull", pullKey(it.pull)+" "+ink(mark+" "+words, c)+dim("  p opens it"))...)
	}
	for _, sub := range i.subs {
		out = append(out, field("part", statusMark(sub.status)+" "+dim(sub.id)+" "+oneLine(sub.title))...)
	}
	return append(append(out, ""), markdown(i.text, w)...)
}

// usesLine only names links, and the screen lists them anyway.
var usesLine = regexp.MustCompile("(?m)^Uses: .*$")

func (s *screen) thingDetail(t *thing, w int) []string {
	out := []string{pill(t.kind, accent) + dim("  "+oneLine(t.area)), "", bold(cutTo(oneLine(t.name), w)), ""}
	if t.gone {
		out = append(out, ink("! It is no longer in the code", warn), "")
	}
	text := strings.TrimSpace(usesLine.ReplaceAllString(t.text, "") + "\n\n" + t.about)
	if text == "" {
		out = append(out, ink("! No explanation yet", warn))
	} else {
		out = append(out, markdown(text, w)...)
	}
	n := 0
	list := func(title string, keys []string) {
		if len(keys) > 0 {
			out = append(out, "", bold(ink(fmt.Sprintf("%s %d", title, len(keys)), accent)))
		}
		for _, k := range keys {
			n++
			s.files = append(s.files, len(out))
			kind, name, _ := strings.Cut(k, " ")
			if n == s.link {
				out = append(out, ground(ink("▌ ", accent)+dim(kind)+" "+bold(oneLine(name)), w, raised))
			} else {
				out = append(out, "  "+dim(kind)+" "+cutTo(oneLine(name), w-len(kind)-3))
			}
		}
	}
	list("Used by", t.usedBy)
	list("Uses", t.uses)
	if t.file != "" {
		out = append(out, "", dim(fmt.Sprintf("%s:%d", oneLine(t.file), t.line)))
	}
	return out
}

// changes is what a pull request does to the inventory.
func (s *screen) changes(key string, w int) []string {
	const most = 12
	f := s.fetched[key]
	switch {
	case f == nil:
		return nil
	case !f.done:
		return field("inventory", s.spinner())
	case f.err != nil:
		return field("inventory", dim(cutTo("unknown: "+oneLine(f.err.Error()), w-12)))
	case len(f.changes) == 0:
		return field("inventory", dim("the same"))
	}
	out := []string{"", bold(ink(fmt.Sprintf("Inventory %d", len(f.changes)), accent))}
	for _, c := range f.changes[:min(most, len(f.changes))] {
		sign := ink(c.sign, map[string]color.Color{"+": good, "-": bad, "~": warn}[c.sign])
		used := ""
		if n := len(c.usedBy); n > 0 {
			used = dim("  used by " + strconv.Itoa(n))
		}
		out = append(out, ends(sign+" "+dim(c.kind)+" "+oneLine(c.name), used, w))
	}
	if more := len(f.changes) - most; more > 0 {
		out = append(out, dim(fmt.Sprintf("  and %d more", more)))
	}
	return out
}

// walks are the journeys that a pull request has pictures of.
func (s *screen) walks(it *item) []walk {
	if it == nil || it.pull == nil || s.tab != pullsTab {
		return nil
	}
	if f := s.fetched[it.fetch+shotsKey+s.project().data.shots]; f != nil {
		return f.walks
	}
	return nil
}

func (s *screen) journeys(it *item, w int) []string {
	f := s.fetched[it.fetch+shotsKey+s.project().data.shots]
	switch {
	case f == nil:
		return nil
	case !f.done:
		return field("journeys", s.spinner())
	case f.err != nil:
		return field("journeys", dim(cutTo("unknown: "+oneLine(f.err.Error()), w-12)))
	}
	var out []string
	for _, x := range f.walks {
		out = append(out, "", ends(bold(ink("Journey ", accent)+oneLine(x.journey)), "  "+dim("v opens it"), w))
		if from := x.source(); from != "" {
			out = append(out, ink("! "+from, warn))
		}
		for n, st := range x.steps {
			c := map[string]color.Color{stepChanged: warn, stepNew: good, stepGone: bad}[st.state]
			words := dim(st.words())
			if c != nil {
				words = ink(st.words(), c)
			}
			out = append(out, ends(dim(fmt.Sprintf("%3d ", n+1))+oneLine(st.title), "  "+words, w))
		}
	}
	return out
}

func (s *screen) pullDetail(it *item, w int) []string {
	p := it.pull
	if s.reading && !s.about {
		return s.late(it.fetch, w, func(f *fetched) []string { return s.diff(f, w) })
	}
	mark, words, c := p.state()
	out := []string{pill(mark+" "+words, c), "",
		bold(cutTo(oneLine(p.Title), w)), dim(oneLine(p.Head) + " → " + oneLine(p.Base)), ""}
	if p.unknownChecks {
		out = append(out, field("checks", dim("this token can't read them"))...)
	}
	var fine int
	for _, x := range p.Checks {
		switch x.result() {
		case failed:
			out = append(out, field("check", ink("✗ ", bad)+oneLine(x.title()))...)
		case running:
			out = append(out, field("check", ink("◐ ", warn)+oneLine(x.title()))...)
		default:
			fine++
		}
	}
	if fine > 0 {
		out = append(out, field("checks", ink("✓ ", good)+fmt.Sprintf("%d passed", fine))...)
	}
	out = append(out, field("files", strconv.Itoa(len(p.Files)))...)
	out = append(out, s.changes(it.fetch+changesKey, w)...)
	out = append(out, s.journeys(it, w)...)
	out = append(out, "")
	if strings.TrimSpace(p.Body) == "" {
		out = append(out, dim("No description"))
	} else {
		out = append(out, markdown(p.Body, w)...)
	}
	if s.reading || s.about {
		return out
	}
	out = append(out, "", ink(strings.Repeat("─", w), line), "")
	return append(out, s.late(it.fetch, w, func(f *fetched) []string {
		lines := s.diff(f, w)
		for i := range s.files {
			s.files[i] += len(out)
		}
		return lines
	})...)
}

func (s *screen) diff(f *fetched, w int) []string {
	if strings.TrimSpace(f.diff) == "" {
		return []string{dim("Nothing changed")}
	}
	lines, files := diffLines(f.diff, w)
	s.files = files
	return lines
}

// empty says why a page has no items, and what to do about it.
func (s *screen) empty() []string {
	p := s.project()
	d := p.data
	switch {
	case d == nil:
		return []string{s.spinner() + " Reading " + oneLine(p.name) + "…"}
	case s.query != "" && len(s.all()) > 0:
		return []string{"Nothing here has " + strconv.Quote(s.query) + ".", dim("esc clears the search")}
	case s.tab == inventoryTab && d.thingErr != nil:
		return append(strings.Split(ansi.Wrap(ink("✗ ", bad)+oneLine(d.thingErr.Error()), s.main(), ""), "\n"), dim("r tries again"))
	case s.tab == inventoryTab:
		return []string{"No inventory yet.", dim("/inventory in your agent writes it.")}
	case s.tab == pullsTab && d.prsErr != nil:
		return append(strings.Split(ansi.Wrap(ink("✗ ", bad)+d.prsErr.Error(), s.main(), ""), "\n"), dim("r tries again"))
	case s.tab == pullsTab:
		return []string{ink("✓ ", good) + "No open pull requests"}
	case d.boardErr != nil:
		return append(strings.Split(ansi.Wrap(ink("✗ ", bad)+oneLine(d.boardErr.Error()), s.main(), ""), "\n"), dim("r tries again"))
	case d.board == nil && p.r.cfg.Tracker.Kind == "linear":
		return []string{"This project plans in Linear.", dim("This page reads only the markdown tracker for now.")}
	case d.board == nil:
		return []string{"This project has no tracker.", dim("/setup-factory in your agent sets one up.")}
	case s.tab == designTab:
		return []string{"No designs yet.", dim("It says how a project will be built. Small work needs none.")}
	case s.tab == planTab:
		return []string{"No plans yet.", dim("/factory plan in your agent writes the first one.")}
	}
	return []string{"No tasks yet.", dim(`factory issues new "<title>" writes the first one.`)}
}

// list draws the items in w columns, keeping the chosen one in sight.
func (s *screen) list(w, h int) []string {
	items := s.items()
	if len(items) == 0 {
		return s.empty()
	}
	_, at := s.selected()
	var out []string
	many := map[string]int{}
	for _, it := range items {
		many[it.group]++
	}
	group, from, to := "", 0, 0
	for n, it := range items {
		start := len(out)
		if it.group != group {
			if len(out) > 0 {
				out = append(out, "")
			}
			group = it.group
			out = append(out, dim(fmt.Sprintf("%s %d", group, many[group])))
		}
		edge, title := "  ", it.title
		if n == at {
			edge, title = ink("▌ ", accent), bold(it.title)
		}
		if it.id != "" {
			title = dim(it.id) + " " + title
		}
		// The end moves to the second line, so the title keeps the room.
		rows := []string{edge + it.mark + " " + title}
		if it.note != "" {
			rows = append(rows, ends(edge+"  "+dim(it.note), it.end+" ", w))
		}
		for i, r := range rows {
			if n == at {
				rows[i] = ground(r, w, raised)
			} else {
				rows[i] = pad(r, w)
			}
		}
		out = append(out, rows...)
		if n == at {
			from, to = start, len(out)
		}
	}
	// Half a page of context before the chosen one, when there is as much.
	top := max(0, min((from+to)/2-h/2, len(out)-h))
	return out[top:min(len(out), top+h)]
}

func (s *screen) sidebar(h int) (out []string) {
	for n, p := range s.projects {
		mark, words := s.spinner(), "reading…"
		if d := p.data; d != nil {
			mark, words = ink("✓", good), "nothing waits"
			if d.prsErr != nil || d.boardErr != nil {
				mark, words = ink("?", warn), "can't read it all"
			} else if y := d.yours() + s.agentsWaiting(p); y > 0 {
				mark, words = ink("!", warn), fmt.Sprintf("%d for you", y)
			}
		}
		w := sideWidth - 2
		edge, name := "  ", oneLine(p.name)
		if n == s.at {
			edge, name = ink("▌ ", accent), bold(name)
		}
		rows := []string{ends(edge+dim(strconv.Itoa(n+1))+" "+name, mark+" ", w), edge + "  " + dim(words)}
		if n == s.at {
			rows = []string{ground(rows[0], w, raised), ground(rows[1], w, raised)}
		}
		out = append(out, append(rows, "")...)
	}
	top := max(0, min(s.at*3+3-h, len(out)-h))
	return out[top:]
}

func (d *loaded) yours() (n int) {
	for _, p := range d.prs {
		if p.yours() {
			n++
		}
	}
	return n
}

func (s *screen) header(w int) string {
	building, waiting, blind := 0, 0, false
	for _, p := range s.projects {
		if p.data == nil {
			continue
		}
		waiting += p.data.yours() + s.agentsWaiting(p)
		blind = blind || p.data.prsErr != nil
		if p.data.board != nil {
			building += count(p.data.board.issues, inProgress)
		}
	}
	right := ""
	if w >= 60 {
		right = dim(fmt.Sprintf("%d in progress", building)) + "   "
	}
	if waiting > 0 {
		right += ink(fmt.Sprintf("%d for you", waiting), warn)
	} else if blind {
		right += ink("pull requests unknown", warn)
	} else {
		right += dim("nothing for you")
	}
	title := ink("■ ", accent) + bold("Factory")
	if len(s.projects) == 1 || s.side() == 0 {
		title += dim("  " + oneLine(s.project().name))
	}
	return ends(title, right, w)
}

// tabCount is how many things a page has that matter.
func (d *loaded) tabCount(tab int) (n int) {
	switch {
	case d == nil:
	case tab == pullsTab:
		n = len(d.prs)
	case tab == tasksTab && d.board != nil:
		n = len(d.board.issues) - count(d.board.issues, done) - count(d.board.issues, canceled)
	case tab == inventoryTab && d.things != nil:
		n = len(d.things.things)
	case tab == planTab || tab == designTab:
		for _, x := range d.plans {
			if (x.kind == "design") == (tab == designTab) {
				n++
			}
		}
	}
	return n
}

// tabLines names every page, with less about the others when it is narrow, and
// at last only the page that is open.
func (s *screen) tabLines(w int) (names, rule string) {
	d := s.project().data
	loose := 0
	if d != nil {
		for _, it := range s.agentItems(d.taskItems()) {
			if it.issue == nil {
				loose++
			}
		}
	}
	count := func(d *loaded, tab int) int {
		if tab == tasksTab {
			return d.tabCount(tab) + loose
		}
		return d.tabCount(tab)
	}
	for _, counts := range []bool{true, false} {
		names, rule = "", ""
		used := 0
		for i, label := range tabs {
			if n := count(d, i); n > 0 && (counts || i == s.tab) {
				label += " " + strconv.Itoa(n)
			}
			if i > 0 {
				names += "   "
				rule += ink("───", line)
				used += 3
			}
			if i == s.tab {
				names += bold(ink(label, accent))
				rule += ink(strings.Repeat("━", len(label)), accent)
			} else {
				names += dim(label)
				rule += ink(strings.Repeat("─", len(label)), line)
			}
			used += len(label)
		}
		if used <= w {
			return names, rule + ink(strings.Repeat("─", w-used), line)
		}
	}
	label := tabs[s.tab]
	if n := count(d, s.tab); n > 0 {
		label += " " + strconv.Itoa(n)
	}
	return ends(dim("‹ ")+bold(ink(label, accent))+dim(" ›"), dim(fmt.Sprintf("%d of %d", s.tab+1, len(tabs))), w),
		ink(strings.Repeat("─", w), line)
}

func (s *screen) footer(w int) string {
	p := s.project()
	if a := s.asking; a != nil {
		if w < 60 {
			return ink(fmt.Sprintf("Approve #%d?", a.Number), warn) + "  " + bold("y") + dim(" yes")
		}
		return ink(fmt.Sprintf("Approve #%d at %.7s on GitHub?", a.Number, a.Commit), warn) + "  " + bold("y") + dim(" yes   any other key no")
	}
	if s.typing {
		return ink("/", accent) + s.query + ink("█", accent) + dim("   enter keeps it   esc clears")
	}
	if s.note != "" {
		return cutTo(oneLine(s.note), w)
	}
	it := s.item()
	type hint struct {
		text string
		rank int // the highest go first when there is no room
	}
	var keys []hint
	key := func(rank int, k, does string) { keys = append(keys, hint{ink(k, accent) + " " + dim(does), rank}) }
	if s.reading || len(s.trail) > 0 {
		key(0, "esc", "back")
	} else if s.query != "" {
		key(0, "esc", "clear /"+s.query)
	}
	if s.reading {
		key(3, "↑↓", "scroll")
	} else {
		key(3, "↑↓", "choose")
		key(2, "←→", "page")
	}
	if it != nil {
		if it.thing != nil && s.link > 0 {
			key(1, "enter", "follow")
		} else if !s.reading {
			key(1, "enter", map[bool]string{true: "diff", false: "read"}[s.tab == pullsTab])
		}
		key(5, "space", "more")
		if it.thing != nil {
			key(3, "n/N", "link")
			key(2, "/", "search")
		}
		if s.tab == pullsTab {
			if s.reading {
				key(4, "n/N", "file")
				key(4, "d", map[bool]string{true: "diff", false: "about"}[s.about])
			}
			if len(s.walks(it)) > 0 {
				key(2, "v", "journeys")
			}
			key(1, "a", "approve")
		} else if it.pull != nil {
			key(3, "p", "pull request")
		}
		if it.agent != nil && it.agent.state != agentEnded {
			key(1, "s", "its tab")
		} else if s.tab == tasksTab && it.issue != nil && inRex() {
			key(1, "s", "start")
		}
		if it.file != "" {
			key(4, "e", "edit")
		}
		if it.pull != nil {
			key(5, "o", "browser")
		}
	}
	if len(s.projects) > 1 {
		key(3, "1-9", "project")
	}
	key(6, "r", "refresh")
	key(1, "q", "quit")
	right := ""
	if p.loading {
		right = "  " + s.spinner()
	} else if p.data != nil {
		right = "  " + dim(p.data.at.Format("15:04"))
	}
	for {
		var texts []string
		worst := 0
		for i, k := range keys {
			texts = append(texts, k.text)
			if k.rank >= keys[worst].rank {
				worst = i
			}
		}
		left := strings.Join(texts, "  ")
		if ansi.StringWidth(left)+ansi.StringWidth(right) <= w || len(keys) == 1 {
			return ends(left, right, w)
		}
		keys = slices.Delete(keys, worst, worst+1)
	}
}

// warning is what makes the page less than the whole truth.
func (s *screen) warning() string {
	d := s.project().data
	if d == nil {
		return ""
	}
	if s.tab == inventoryTab {
		if d.things != nil && len(d.things.problems) > 0 {
			return plural(len(d.things.problems), "problem") + " here; see factory inventory"
		}
		return ""
	}
	if s.tab != pullsTab && d.board != nil {
		if n := len(d.board.problems); n > 0 {
			return plural(n, "file") + " could not be read; see factory issues check"
		}
		if d.board.offline {
			return "GitHub did not answer, so a merged task may not show as done"
		}
		if s.tab != tasksTab && d.prsErr != nil {
			return "GitHub did not answer, so proposed plans are missing"
		}
	}
	if s.tab == pullsTab && len(d.prs) == 100 {
		return "Only the 100 newest are here"
	}
	return ""
}

func (s *screen) page(w, h int) []string {
	window := func() []string {
		lines := s.detail()
		s.scroll = max(0, min(s.scroll, len(lines)-s.room()))
		return lines[s.scroll:min(len(lines), s.scroll+s.room())]
	}
	if s.item() == nil {
		return s.empty()
	}
	if s.reading {
		return window()
	}
	if s.stacked() {
		top := make([]string, s.listHeight())
		copy(top, s.list(w, s.listHeight()))
		return append(append(top, ink(strings.Repeat("─", w), line)), window()...)
	}
	if !s.wide() {
		return s.list(w, h)
	}
	left, right := s.list(s.listWidth(), h), window()
	out := make([]string, h)
	for i := range out {
		a, b := "", ""
		if i < len(left) {
			a = left[i]
		}
		if i < len(right) {
			b = right[i]
		}
		out[i] = pad(a, s.listWidth()) + ink(" │ ", line) + b
	}
	return out
}

func (s *screen) render() string {
	if s.width < smallest || s.height < lowest {
		return "Make this window larger"
	}
	w, h := s.main(), s.space()
	names, rule := s.tabLines(w)
	body, out := []string{names, rule}, []string{}
	if s.height >= tallFrom {
		body, out = append(body, ""), []string{s.header(s.width - 4), ""}
	}
	h += len(body)
	body = append(body, s.page(w, s.space())...)
	side := []string{}
	if s.side() > 0 {
		side = s.sidebar(h)
	}
	for i := range h {
		row := ""
		if s.side() > 0 {
			if i < len(side) {
				row = side[i]
			}
			row = pad(row, s.side())
		}
		if i < len(body) {
			row += cutTo(body[i], w)
		}
		out = append(out, row)
	}
	warning := ""
	if t := s.warning(); t != "" {
		warning = ink("! "+t, warn)
	}
	out = append(out, warning, s.footer(s.width-4))
	for i, l := range out {
		out[i] = ground("  "+l, s.width, base)
	}
	return strings.Join(out, "\n")
}

func (s *screen) View() tea.View {
	v := tea.NewView("")
	if s.width > 0 {
		v.Content = s.render()
	}
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "Factory · " + filepath.Base(s.project().r.root)
	return v
}
