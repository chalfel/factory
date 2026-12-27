package main

import (
	"html"
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// A flowchart is drawn as a tree, because long labels side by side do not fit
// a terminal. Each box opens where it first appears; ↑ points back at it.

type flowNode struct {
	text   string
	choice bool
	group  string // the subgraph it is in
	out    []flowEdge
	in     int
}

type flowEdge struct {
	to, label, arrow string
}

type flow struct {
	nodes map[string]*flowNode
	order []string
}

var (
	flowHead  = regexp.MustCompile(`^(flowchart|graph)(\s+(TB|TD|BT|RL|LR))?\s*;?$`)
	flowLook  = regexp.MustCompile(`^(style|classDef|class|linkStyle|click|direction|accTitle|accDescr)\b`)
	flowID    = regexp.MustCompile(`^[\p{L}\p{N}_]+([-.][\p{L}\p{N}_]+)*`)
	flowClass = regexp.MustCompile(`^:::[\w-]+`)
	flowArrow = regexp.MustCompile(`^(<?)(-{2,}|={2,}|-\.+-)(>|[xo]\s)`)
	flowLine  = regexp.MustCompile(`^(-{3,}|={3,}|-\.+-)`)
	flowPipe  = regexp.MustCompile(`^\s*\|([^|]*)\|`)
	flowNamed = []*regexp.Regexp{
		regexp.MustCompile(`^(<?)--\s*("[^"]*"|[^\s\->"].*?)\s*--+([>xo]?)`),
		regexp.MustCompile(`^(<?)==\s*("[^"]*"|[^\s=>"].*?)\s*==+([>xo]?)`),
		regexp.MustCompile(`^(<?)-\.\s*("[^"]*"|[^\s.\->"].*?)\s*\.+-([>xo]?)`),
	}
	flowTag    = regexp.MustCompile(`(?i)</?(b|i|u|em|strong|code|small|sub|sup|span|div|p)(\s[^>]*)?>`)
	flowBreak  = regexp.MustCompile(`(?i)<br\s*/?>|\\n`)
	flowEntity = regexp.MustCompile(`#(\w+);`)
	// Longer openings first.
	flowShapes = []struct {
		open  string
		close []string
	}{
		{"(((", []string{")))"}}, {"((", []string{"))"}}, {"([", []string{"])"}}, {"[[", []string{"]]"}},
		{"[(", []string{")]"}}, {"[/", []string{"/]", `\]`}}, {`[\`, []string{`\]`, "/]"}}, {"{{", []string{"}}"}},
		{"{", []string{"}"}}, {"(", []string{")"}}, {"[", []string{"]"}}, {">", []string{"]"}},
	}
)

func flowText(s string) string {
	s = strings.Trim(strings.TrimSpace(s), "\"`")
	s = flowTag.ReplaceAllString(flowBreak.ReplaceAllString(s, " "), "")
	s = flowEntity.ReplaceAllStringFunc(s, func(e string) string {
		if e[1] >= '0' && e[1] <= '9' {
			return html.UnescapeString("&" + e)
		}
		return html.UnescapeString("&" + e[1:])
	})
	// An entity can spell a control character.
	return strings.Join(strings.Fields(clean(s)), " ")
}

// parseFlow reads a flowchart. It says no to anything it does not know, so
// that a drawing never leaves out a part of the diagram.
func parseFlow(source string) (*flow, bool) {
	f := &flow{nodes: map[string]*flowNode{}}
	var groups []string
	head := false
	for _, l := range strings.Split(source, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "%%") {
			continue
		}
		if !head {
			if !flowHead.MatchString(l) {
				return nil, false
			}
			head = true
			continue
		}
		if name, ok := strings.CutPrefix(l, "subgraph"); ok && (name == "" || name[0] == ' ') {
			name = strings.TrimSpace(name)
			if _, title, ok := strings.Cut(name, "["); ok {
				name = strings.TrimSuffix(title, "]")
			}
			groups = append(groups, flowText(name))
			continue
		}
		if strings.TrimSuffix(l, ";") == "end" {
			if len(groups) == 0 {
				return nil, false
			}
			groups = groups[:len(groups)-1]
			continue
		}
		if flowLook.MatchString(l) {
			continue
		}
		if !f.statement(l, strings.Join(groups, " / ")) {
			return nil, false
		}
	}
	return f, len(f.order) > 0 && len(groups) == 0
}

func (f *flow) statement(s, group string) bool {
	var from []string
	var by flowEdge
	for {
		var to []string
		for {
			id, rest, ok := f.node(strings.TrimSpace(s), group)
			if !ok {
				return false
			}
			to, s = append(to, id), strings.TrimSpace(rest)
			if !strings.HasPrefix(s, "&") {
				break
			}
			s = s[1:]
		}
		for _, a := range from {
			for _, b := range to {
				f.nodes[a].out = append(f.nodes[a].out, flowEdge{b, by.label, by.arrow})
				if a != b {
					f.nodes[b].in++
				}
			}
		}
		from = to
		if rest, ok := strings.CutPrefix(s, ";"); ok {
			if s = strings.TrimSpace(rest); s == "" {
				return true
			}
			from = nil
			continue
		}
		if s == "" {
			return true
		}
		var ok bool
		if by, s, ok = link(s); !ok {
			return false
		}
	}
}

func (f *flow) node(s, group string) (id, rest string, ok bool) {
	id = flowID.FindString(s)
	if id == "" {
		return "", "", false
	}
	s = s[len(id):]
	n := f.nodes[id]
	if n == nil {
		n = &flowNode{text: id, group: group}
		f.nodes[id] = n
		f.order = append(f.order, id)
	} else if n.group == "" {
		n.group = group
	}
	for _, shape := range flowShapes {
		inside, found := strings.CutPrefix(s, shape.open)
		if !found {
			continue
		}
		from := 0
		if t := strings.TrimLeft(inside, " "); strings.HasPrefix(t, `"`) {
			end := strings.Index(t[1:], `"`)
			if end < 0 {
				return "", "", false
			}
			from = len(inside) - len(t) + end + 2
		}
		end, size := -1, 0
		for _, c := range shape.close {
			if i := strings.Index(inside[from:], c); i >= 0 && (end < 0 || from+i < end) {
				end, size = from+i, len(c)
			}
		}
		if end < 0 {
			return "", "", false
		}
		if t := flowText(inside[:end]); t != "" {
			n.text = t
		}
		n.choice, s = shape.open == "{", inside[end+size:]
		break
	}
	return id, s[len(flowClass.FindString(s)):], true
}

func link(s string) (e flowEdge, rest string, ok bool) {
	var back, head string
	if m := flowArrow.FindStringSubmatch(s); m != nil {
		back, head, rest = m[1], strings.TrimSpace(m[3]), s[len(m[0]):]
	} else if m := flowLine.FindString(s); m != "" {
		rest = s[len(m):]
	} else {
		for _, named := range flowNamed {
			if m := named.FindStringSubmatch(s); m != nil {
				back, e.label, head, rest = m[1], flowText(m[2]), m[3], s[len(m[0]):]
				ok = true
				break
			}
		}
		if !ok {
			return e, s, false
		}
	}
	if m := flowPipe.FindStringSubmatch(rest); m != nil && e.label == "" {
		e.label, rest = flowText(m[1]), rest[len(m[0]):]
	}
	e.arrow = map[string]string{"": "—", ">": "→", "x": "×", "o": "∘"}[head]
	if back != "" {
		e.arrow = "↔"
	}
	return e, rest, true
}

// drawFlow gives nothing when the source is not a flowchart it can draw whole.
func drawFlow(source string, width int) []string {
	f, ok := parseFlow(source)
	if !ok {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	fits := true
	put := func(first, next, s string) {
		w := width - max(ansi.StringWidth(first), ansi.StringWidth(next))
		if w < 16 {
			fits = false
			return
		}
		for i, l := range strings.Split(ansi.Wrap(s, w, ""), "\n") {
			if i > 0 {
				first = next
			}
			out = append(out, ink(first, faint)+l)
		}
	}
	box := func(id string) string {
		n := f.nodes[id]
		s := n.text
		if n.choice {
			s = ink("◇ ", warn) + s
		}
		if seen[id] {
			return s + dim(" ↑")
		}
		if n.group != "" {
			s += dim(" · " + n.group)
		}
		return s
	}
	var below func(id, lead string)
	below = func(id, lead string) {
		edges := f.nodes[id].out
		for i, e := range edges {
			first, next := lead+"├─ ", lead+"│  "
			if i == len(edges)-1 {
				first, next = lead+"└─ ", lead+"   "
			}
			s := e.arrow + " " + box(e.to)
			if e.label != "" {
				s = ink(e.label, accent) + " " + s
			}
			under := next
			if len(edges) == 1 {
				// A chain goes straight down and keeps its width.
				first, next, under = lead, lead+"  ", lead
				s = map[string]string{"→": "↓", "↔": "↕", "—": "│"}[e.arrow] + " " + box(e.to)
				if s[0] == ' ' {
					s = e.arrow + s
				}
				if e.label != "" {
					s = strings.Replace(s, " ", " "+ink(e.label+":", accent)+" ", 1)
				}
			}
			put(first, next, s)
			if !seen[e.to] {
				seen[e.to] = true
				below(e.to, under)
			}
		}
	}
	start := func(id string) {
		if seen[id] {
			return
		}
		if len(out) > 0 {
			out = append(out, "")
		}
		put("", "", box(id))
		seen[id] = true
		below(id, "")
	}
	for _, id := range f.order {
		if f.nodes[id].in == 0 {
			start(id)
		}
	}
	for _, id := range f.order { // what is left is only in circles
		start(id)
	}
	if !fits {
		return nil
	}
	return out
}

// diagrams splits Markdown at the flowcharts it can draw.
func diagrams(s string, width int, prose func(string) []string) []string {
	lines := strings.Split(s, "\n")
	var out []string
	add := func(part []string) {
		if len(out) > 0 && len(part) > 0 {
			out = append(out, "")
		}
		out = append(out, part...)
	}
	from := 0
	for i := 0; i < len(lines); i++ {
		mark := fence(lines[i])
		if mark == "" {
			continue
		}
		end := i + 1
		for end < len(lines) && !(strings.HasPrefix(fence(lines[end]), mark) && strings.Trim(lines[end], " \t\r`~") == "") {
			end++
		}
		language := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(lines[i]), "`~"))
		if language == "mermaid" && end < len(lines) {
			if drawn := drawFlow(strings.Join(lines[i+1:end], "\n"), width); drawn != nil {
				if before := lines[from:i]; slices.ContainsFunc(before, func(l string) bool { return strings.TrimSpace(l) != "" }) {
					add(prose(strings.Join(before, "\n")))
				}
				add(drawn)
				from = end + 1
			}
		}
		i = end
	}
	if rest := strings.Join(lines[min(from, len(lines)):], "\n"); from == 0 || strings.TrimSpace(rest) != "" {
		add(prose(rest))
	}
	return out
}

// fence is the run of marks that opens or closes a block of code.
func fence(l string) string {
	t := strings.TrimLeft(l, " ")
	if len(l)-len(t) > 3 {
		return ""
	}
	for _, c := range []string{"`", "~"} {
		if n := len(t) - len(strings.TrimLeft(t, c)); n >= 3 {
			return t[:n]
		}
	}
	return ""
}
