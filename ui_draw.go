package main

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/glamour/v2"
	glamouransi "charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The screen paints its own ground, so it looks the same on every theme.
var (
	base   = lipgloss.Color("#17161c")
	raised = lipgloss.Color("#26242e")
	text   = lipgloss.Color("#e9e7ef")
	faint  = lipgloss.Color("#8d899b")
	line   = lipgloss.Color("#3a3745")
	accent = lipgloss.Color("#f07ac0")
	good   = lipgloss.Color("#7ddc9a")
	warn   = lipgloss.Color("#f5bd5c")
	bad    = lipgloss.Color("#ff7a7a")
	added  = lipgloss.Color("#1b3327")
	gone   = lipgloss.Color("#3b2028")
)

func ink(s string, c color.Color) string { return lipgloss.NewStyle().Foreground(c).Render(s) }
func dim(s string) string                { return ink(s, faint) }
func bold(s string) string               { return lipgloss.NewStyle().Bold(true).Render(s) }

func pill(s string, c color.Color) string {
	return lipgloss.NewStyle().Bold(true).Foreground(base).Background(c).Render(" " + s + " ")
}

func cutTo(s string, width int) string { return ansi.Truncate(s, max(0, width), "…") }

func pad(s string, width int) string {
	s = cutTo(s, width)
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

// ends puts b at the right edge and gives a what is left.
func ends(a, b string, width int) string {
	b = cutTo(b, width)
	return pad(a, width-ansi.StringWidth(b)) + b
}

// ground fills the line with bg and text, also after each reset inside it.
func ground(s string, width int, bg color.Color) string {
	on := ansi.NewStyle().ForegroundColor(text).BackgroundColor(bg).String()
	s = pad(s, width)
	for _, reset := range []string{"\x1b[m", "\x1b[0m", "\x1b[39m", "\x1b[49m"} {
		s = strings.ReplaceAll(s, reset, reset+on)
	}
	return on + s + "\x1b[m"
}

func gauge(part, of, width int, c color.Color) string {
	n := 0
	if of > 0 {
		n = part * width / of
	}
	return ink(strings.Repeat("━", n), c) + ink(strings.Repeat("━", max(0, width-n)), line)
}

// field is a label and its value; nothing when there is no value.
func field(label, value string) []string {
	if value == "" {
		return nil
	}
	return []string{pad(dim(label), 12) + value}
}

func markdown(s string, width int) []string {
	return diagrams(clean(s), width, func(part string) []string { return prose(part, width) })
}

func prose(s string, width int) []string {
	c := styles.DarkStyleConfig
	word, soft, strong, code := "#e9e7ef", "#8d899b", "#f07ac0", "#f5bd5c"
	none, zero := "", uint(0)
	c.Document.Margin = &zero
	c.Document.BlockPrefix, c.Document.BlockSuffix = none, none
	c.Document.Color = &word
	c.H1.Prefix, c.H1.Suffix = none, none
	c.H1.Color, c.H1.BackgroundColor = &strong, nil
	c.H2.Prefix, c.H3.Prefix = none, none
	c.H2.Color, c.H3.Color = &strong, &word
	c.BlockQuote.Color = &soft
	c.Code.Prefix, c.Code.Suffix = none, none
	c.Code.Color, c.Code.BackgroundColor = &code, nil
	r, err := glamour.NewTermRenderer(glamour.WithStyles(c), glamour.WithWordWrap(width), glamour.WithImageProtocol(glamouransi.ImageProtocolNone))
	if err == nil {
		var out string
		if out, err = r.Render(s); err == nil {
			return strings.Split(strings.Trim(out, "\n"), "\n")
		}
	}
	return strings.Split(ansi.Wrap(s, width, ""), "\n")
}

// diffLines colors a unified diff. files are the lines where each file starts.
func diffLines(diff string, width int) (out []string, files []int) {
	header := false
	for _, l := range strings.Split(strings.TrimRight(clean(diff), "\n"), "\n") {
		l = strings.ReplaceAll(l, "\t", "    ")
		if strings.HasPrefix(l, "diff --git ") {
			header = true
			if len(out) > 0 {
				out = append(out, "")
			}
			files = append(files, len(out))
			_, name, _ := strings.Cut(l, " b/")
			out = append(out, bold(ink("■ ", accent)+cutTo(name, width-2)), ink(strings.Repeat("─", width), line))
			continue
		}
		if strings.HasPrefix(l, "@@") {
			header = false
			out = append(out, dim(cutTo(l, width)))
			continue
		}
		if header {
			// The name is above; keep only what the name does not say.
			for _, p := range []string{"new file", "deleted file", "rename ", "Binary files"} {
				if strings.HasPrefix(l, p) {
					out = append(out, dim(cutTo(l, width)))
				}
			}
			continue
		}
		for _, part := range strings.Split(ansi.Hardwrap(l, width, true), "\n") {
			// The sign has a color of its own: with 256 colors the grounds are close.
			switch {
			case strings.HasPrefix(l, "+"):
				part = ground(ink(part[:1], good)+part[1:], width, added)
			case strings.HasPrefix(l, "-"):
				part = ground(ink(part[:1], bad)+part[1:], width, gone)
			case strings.HasPrefix(l, `\`):
				part = dim(part)
			}
			out = append(out, part)
		}
	}
	return out, files
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}
