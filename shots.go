package main

import (
	"bytes"
	"cmp"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"image"
	"image/draw"
	"image/png"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Shots are pictures of a journey, one for each step, as the software was at
// a commit: shots/<commit>/<journey>/<step>.png in the git directory.

// shotsLast is how long a commit's pictures stay.
const shotsLast = 60 * 24 * time.Hour

const (
	stepSame    = "same"
	stepChanged = "changed"
	stepNew     = "new"
	stepGone    = "gone"
	stepAlone   = "" // nobody took this journey's pictures before the change
)

type step struct {
	title         string
	state         string
	part          float64           // of the picture that changed
	where         []image.Rectangle // it changed, when the sizes are equal
	size          image.Point
	before, after string // files; one is empty when there is no such picture
}

type walk struct {
	journey string
	steps   []step
	// The commits the pictures are from, and how far back each one is from the
	// head and from the base.
	at, base         string
	behind, baseBack int
}

func (s step) words() string {
	switch {
	case s.state != stepChanged:
		return s.state
	case s.part < 0.01:
		return "changed <1%"
	}
	return fmt.Sprintf("changed %.0f%%", s.part*100)
}

func shotsCommand(r *repo, args []string, out io.Writer) error {
	switch {
	case len(args) == 1 && !strings.HasPrefix(args[0], "-"):
		return saveShots(r, args[0], out)
	case len(args) > 0:
		return errors.New("usage: factory shots [<folder>]")
	}
	base, err := git(r.root, "merge-base", r.cfg.Base, "HEAD")
	if err != nil {
		return err
	}
	head, err := git(r.root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	walks, err := readWalks(r, base, head)
	if err != nil {
		return err
	}
	if len(walks) == 0 {
		return errors.New("no pictures of this work; factory shots <folder> keeps them")
	}
	for _, w := range walks {
		fmt.Fprintln(out, w.journey)
		if s := w.source(); s != "" {
			fmt.Fprintln(out, "  ("+s+")")
		}
		for n, s := range w.steps {
			fmt.Fprintln(out, strings.TrimRight(fmt.Sprintf("  %d %s  %s", n+1, s.title, s.words()), " "))
		}
	}
	file, err := writeShotsPage(r, "HEAD", walks)
	if err == nil {
		fmt.Fprintln(out, "\n"+file)
	}
	return err
}

// source says what makes the comparison less than head against base.
func (w walk) source() string {
	var parts []string
	if w.behind > 0 {
		parts = append(parts, "taken "+plural(w.behind, "commit")+" ago")
	}
	if w.base == "" {
		parts = append(parts, "no pictures from before")
	} else if w.baseBack > 0 {
		parts = append(parts, "before is "+plural(w.baseBack, "commit")+" older than the base")
	}
	return strings.Join(parts, ", ")
}

// saveShots keeps a folder of <journey>/<step>.png as what HEAD looks like. A
// journey replaces its earlier pictures at this commit; the others stay.
func saveShots(r *repo, folder string, out io.Writer) error {
	head, err := git(r.root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	found, err := filepath.Glob(filepath.Join(globEscape(folder), "*", "*.png"))
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return fmt.Errorf("%s has no <journey>/<step>.png", folder)
	}
	journeys := map[string][]string{}
	for _, f := range found {
		data, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		name := filepath.Base(filepath.Dir(f))
		journeys[name] = append(journeys[name], f)
	}
	to := r.store(filepath.Join("shots", head))
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	for name, files := range journeys {
		// Whole or not at all: the screen may be reading.
		draft, err := os.MkdirTemp(r.store("shots"), ".draft-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(draft)
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(draft, filepath.Base(f)), data, 0o600); err != nil {
				return err
			}
		}
		if err := os.RemoveAll(filepath.Join(to, name)); err != nil {
			return err
		}
		if err := os.Rename(draft, filepath.Join(to, name)); err != nil {
			return err
		}
	}
	now := time.Now()
	if err := os.Chtimes(to, now, now); err != nil {
		return err
	}
	dropOldShots(r, now)
	fmt.Fprintf(out, "kept %s of %s at %.7s\n", plural(len(found), "picture"), plural(len(journeys), "journey"), head)
	if dirty, err := git(r.root, "status", "--porcelain"); err == nil && dirty != "" {
		fmt.Fprintf(out, "the checkout has changes that %.7s does not: are they in the pictures?\n", head)
	}
	return nil
}

func globEscape(s string) string {
	return regexp.MustCompile(`[\\*?\[]`).ReplaceAllString(s, `\$0`)
}

func dropOldShots(r *repo, now time.Time) {
	entries, _ := os.ReadDir(r.store("shots"))
	for _, e := range entries {
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > shotsLast {
			os.RemoveAll(r.store(filepath.Join("shots", e.Name())))
		}
	}
}

// shotsMark changes when pictures come or go. It is empty without any.
func (r *repo) shotsMark() string {
	var b strings.Builder
	found, _ := filepath.Glob(filepath.Join(globEscape(r.store("shots")), "[0-9a-f]*", "*"))
	for _, f := range found {
		if info, err := os.Stat(f); err == nil {
			fmt.Fprintf(&b, "%s %d\n", f, info.ModTime().UnixNano())
		}
	}
	return b.String()
}

// readWalks compares, for each journey, the newest pictures that the work took
// with the newest that its base has.
func readWalks(r *repo, base, head string) ([]walk, error) {
	list := func(of ...string) ([]string, error) {
		out, err := git(r.root, append([]string{"rev-list", "-n", "500"}, of...)...)
		return lines(out), err
	}
	work, err := list(head, "^"+base)
	if err != nil {
		return nil, err
	}
	before, err := list(base)
	if err != nil {
		return nil, err
	}
	var walks []walk
	seen := map[string]bool{}
	for n, commit := range work {
		entries, err := os.ReadDir(r.store(filepath.Join("shots", commit)))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, e := range entries {
			if seen[e.Name()] {
				continue
			}
			seen[e.Name()] = true
			w := walk{journey: e.Name(), at: commit, behind: n}
			after, err := pictures(r, commit, w.journey)
			if err != nil {
				return nil, err
			}
			var old []string
			for back, c := range before {
				if old, err = pictures(r, c, w.journey); err != nil {
					return nil, err
				} else if len(old) > 0 {
					w.base, w.baseBack = c, back
					break
				}
			}
			if w.steps, err = compare(old, after); err != nil {
				return nil, err
			}
			walks = append(walks, w)
		}
	}
	slices.SortFunc(walks, func(a, b walk) int { return cmp.Compare(a.journey, b.journey) })
	return walks, nil
}

func pictures(r *repo, commit, journey string) ([]string, error) {
	folder := r.store(filepath.Join("shots", commit, journey))
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var files []string
	for _, e := range entries {
		files = append(files, filepath.Join(folder, e.Name()))
	}
	slices.SortFunc(files, func(a, b string) int {
		return cmp.Or(cmp.Compare(stepNumber(a), stepNumber(b)), cmp.Compare(a, b))
	})
	return files, err
}

// numbered is "01 Opens the page", "1-opens" or "2. pays".
var numbered = regexp.MustCompile(`^(\d+)[ ._-]+`)

func stepNumber(file string) (n int) {
	if m := numbered.FindStringSubmatch(filepath.Base(file)); m != nil {
		fmt.Sscan(strings.TrimLeft(m[1], "0"), &n)
	}
	return n
}

func stepTitle(file string) string {
	name := strings.TrimSuffix(filepath.Base(file), ".png")
	return cmp.Or(numbered.ReplaceAllString(name, ""), name)
}

// compare matches steps by title, because a new one renumbers the rest.
func compare(before, after []string) (steps []step, err error) {
	left := slices.Clone(before)
	for _, f := range after {
		s := step{title: stepTitle(f), after: f, state: stepNew}
		if len(before) == 0 {
			s.state = stepAlone
		}
		if i := slices.IndexFunc(left, func(b string) bool { return stepTitle(b) == s.title }); i >= 0 {
			s.before = left[i]
			left = slices.Delete(left, i, i+1)
			if err = s.look(); err != nil {
				return nil, err
			}
			if s.state = stepSame; s.part > 0 {
				s.state = stepChanged
			}
		}
		steps = append(steps, s)
	}
	for _, b := range left {
		steps = append(steps, step{title: stepTitle(b), before: b, state: stepGone})
	}
	return steps, nil
}

// look finds how much of the picture has another color, and where.
func (s *step) look() error {
	a, err := os.ReadFile(s.before)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(s.after)
	if err != nil {
		return err
	}
	if bytes.Equal(a, b) {
		return nil
	}
	x, err := pixels(a)
	if err != nil {
		return fmt.Errorf("%s: %w", s.before, err)
	}
	y, err := pixels(b)
	if err != nil {
		return fmt.Errorf("%s: %w", s.after, err)
	}
	if s.size = x.Rect.Size(); x.Rect != y.Rect {
		s.part = 1
		return nil
	}
	n := 0
	near := map[image.Point]image.Rectangle{} // what changed in each square of the picture
	for i := 0; i < len(x.Pix); i += 4 {
		if !bytes.Equal(x.Pix[i:i+4], y.Pix[i:i+4]) {
			n++
			at := image.Pt(i/4%s.size.X, i/4/s.size.X)
			near[at.Div(square)] = near[at.Div(square)].Union(image.Rectangle{Min: at, Max: at.Add(image.Pt(1, 1))})
		}
	}
	s.part = float64(n) / float64(max(1, len(x.Pix)/4))
	s.where = areas(near)
	return nil
}

const square = 32

// areas joins the squares that touch.
func areas(near map[image.Point]image.Rectangle) (out []image.Rectangle) {
	for len(near) > 0 {
		var area image.Rectangle
		var next []image.Point
		for at := range near {
			next = append(next, at)
			break
		}
		for len(next) > 0 {
			at := next[0]
			next = next[1:]
			r, ok := near[at]
			if !ok {
				continue
			}
			delete(near, at)
			area = area.Union(r)
			for d := range 9 {
				next = append(next, at.Add(image.Pt(d%3-1, d/3-1)))
			}
		}
		out = append(out, area)
	}
	slices.SortFunc(out, func(a, b image.Rectangle) int {
		return cmp.Or(cmp.Compare(a.Min.Y, b.Min.Y), cmp.Compare(a.Min.X, b.Min.X))
	})
	return out
}

func pixels(data []byte) (*image.NRGBA, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	out := image.NewNRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(out, out.Rect, img, img.Bounds().Min, draw.Src)
	return out, nil
}

// box is an area that changed, in percents of the picture.
type box struct{ Left, Top, Width, Height float64 }

func (s step) boxes() (out []box) {
	w, h := float64(s.size.X)/100, float64(s.size.Y)/100
	for _, r := range s.where {
		out = append(out, box{float64(r.Min.X) / w, float64(r.Min.Y) / h, float64(r.Dx()) / w, float64(r.Dy()) / h})
	}
	return out
}

//go:embed shots.html
var shotsPage string

var shotsTemplate = template.Must(template.New("shots").Parse(shotsPage))

// writeShotsPage puts the pictures side by side for a browser, next to the
// folder they are in.
func writeShotsPage(r *repo, of string, walks []walk) (string, error) {
	type viewStep struct {
		N                           int
		Title, State, Before, After string
		Boxes                       []box
	}
	type viewWalk struct {
		Journey, Source string
		Alone           bool
		Steps           []viewStep
	}
	link := func(file string) string {
		if file == "" {
			return ""
		}
		rel, err := filepath.Rel(r.store(""), file)
		if err != nil {
			return ""
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		for i := range parts {
			parts[i] = url.PathEscape(parts[i])
		}
		return strings.Join(parts, "/")
	}
	page := struct {
		Of    string
		Walks []viewWalk
	}{Of: of}
	for _, w := range walks {
		v := viewWalk{Journey: w.journey, Source: w.source(), Alone: w.base == ""}
		for n, s := range w.steps {
			v.Steps = append(v.Steps, viewStep{n + 1, s.title, s.words(), link(s.before), link(s.after), s.boxes()})
		}
		page.Walks = append(page.Walks, v)
	}
	var b bytes.Buffer
	if err := shotsTemplate.Execute(&b, page); err != nil {
		return "", err
	}
	file := r.store("shots-" + strings.TrimPrefix(of, "#") + ".html")
	return file, os.WriteFile(file, b.Bytes(), 0o600)
}

func openInBrowser(file string) error {
	command := "xdg-open"
	if runtime.GOOS == "darwin" {
		command = "open"
	}
	return exec.Command(command, file).Run()
}
