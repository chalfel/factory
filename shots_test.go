package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// picture is a 10x10 one with some white points.
func picture(t *testing.T, white int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	for i := range 100 {
		c := color.NRGBA{A: 255}
		if i < white {
			c = color.NRGBA{255, 255, 255, 255}
		}
		img.Set(i%10, i/10, c)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// take keeps pictures of the journey at HEAD, by step.
func (s sandbox) take(journey string, white map[string]int) {
	s.t.Helper()
	folder := filepath.Join(s.t.TempDir(), "out [1]")
	for step, n := range white {
		sandbox{t: s.t, dir: folder}.write(journey+"/"+step+".png", picture(s.t, n))
	}
	s.want("factory shots '"+folder+"'", 0, "kept ")
}

func shotsSandbox(t *testing.T) sandbox {
	s := newSandbox(t, `{"base":"main"}`)
	s.git("switch", "-qc", "work")
	return s
}

func TestShotsCompareTheWorkWithItsBase(t *testing.T) {
	s := shotsSandbox(t)
	s.take("Pays", map[string]int{"01 Opens": 0, "02 Pays": 0, "03 Old": 0, "10 Leaves": 0})
	s.write("value", "good\n")
	s.commit()
	s.want("factory shots", 1, "no pictures of this work")
	s.take("Pays", map[string]int{"01 Opens": 0, "02 Mail": 5, "3-Pays": 25, "10 Leaves": 0})
	s.want("factory shots", 0, "Pays\n  1 Opens  same\n  2 Mail  new\n  3 Pays  changed 25%\n  4 Leaves  same\n  5 Old  gone\n")
	s.want(`grep -c "<img" .git/factory/shots-HEAD.html; git status --porcelain`, 0, "6\n")

	// A later commit still shows them, and says that they are older.
	s.write("value", "better\n")
	s.commit()
	s.want("factory shots", 0, "(taken 1 commit ago)")
	s.take("Other", map[string]int{"1 <b>": 0})
	s.want("factory shots", 0, "Other\n  (no pictures from before)\n  1 <b>\nPays\n  (taken 1 commit ago)")
	s.want("cat .git/factory/shots-HEAD.html", 0, "1. &lt;b&gt;")
	s.want("cat .git/factory/shots-HEAD.html", 0, "/Other/1%20%3Cb%3E.png")
}

func TestShotsSeeASmallChange(t *testing.T) {
	folder := t.TempDir()
	at := func(name string, change func(*image.NRGBA)) string {
		img := image.NewNRGBA(image.Rect(0, 0, 100, 100))
		change(img)
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(folder, name)
		if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	before := at("before", func(*image.NRGBA) {})
	after := at("after", func(i *image.NRGBA) { i.Pix[3] = 1 })
	steps, err := compare([]string{before}, []string{before, after})
	if err != nil || steps[0].words() != "same" {
		t.Fatal(steps, err)
	}
	after = at("before", func(i *image.NRGBA) {
		i.Set(20, 40, color.White)
		i.Set(29, 44, color.White)
		i.Set(99, 99, color.White)
	})
	before = at("empty", func(*image.NRGBA) {})
	s := step{state: stepChanged, before: before, after: after}
	if err := s.look(); err != nil || s.words() != "changed <1%" {
		t.Fatal(s.words(), err)
	}
	if b := s.boxes(); !slices.Equal(b, []box{{20, 40, 10, 5}, {99, 99, 1, 1}}) {
		t.Errorf("it changed at %+v", b)
	}
}

func TestShotsKeepOnlyWhatIsWhole(t *testing.T) {
	s := shotsSandbox(t)
	s.write("shots/none/readme", "x")
	s.want("factory shots shots", 1, "has no <journey>/<step>.png")
	s.write("shots/bad/1.png", "not a picture")
	s.want("factory shots shots", 1, "1.png: png: invalid format")
	s.want("ls .git/factory/shots", 2, "") // nothing was kept
	s.write("shots/bad/1.png", picture(t, 1))
	s.want("factory shots shots", 0, "the checkout has changes")
	old := filepath.Join(s.dir, ".git/factory/shots/0ld")
	if err := os.Mkdir(old, 0o755); err != nil {
		t.Fatal(err)
	}
	long := time.Now().Add(-shotsLast - time.Hour)
	if err := os.Chtimes(old, long, long); err != nil {
		t.Fatal(err)
	}
	s.want("factory shots shots", 0, "kept 1 picture of 1 journey")
	if out, _ := s.shell("ls -A .git/factory/shots", ""); strings.TrimSpace(out) != s.git("rev-parse", "HEAD") {
		t.Errorf("left behind: %s", out)
	}
}

func TestUIJourneys(t *testing.T) {
	u, s := newUI(t, "c7")
	addInventory(u, s)
	head := u.project().data.prs[2].Commit
	press(u, "left", "home", "down", "left") // to the pull requests
	u.tab = pullsTab
	u.project().chosen[pullsTab] = "#7"
	follow(u, u.fetch())
	if out := u.render(); strings.Contains(out, "Journey") || strings.Contains(out, "journeys") {
		t.Error("there are no pictures yet")
	}
	s.take("Pays the bill", map[string]int{"1 Opens": 0, "2 Pays": 0})
	s.git("switch", "-qd", head)
	s.take("Pays the bill", map[string]int{"1 Opens": 0, "2 Pays": 30})
	s.git("switch", "-q", "main")
	p := u.project()
	_, cmd := u.Update(hereMsg{p, p.r.mark()})
	if !p.loading {
		t.Fatal("new pictures were not seen")
	}
	p.loading = false
	_ = cmd // it also waits for the next look
	follow(u, u.load(p, true))
	shows(t, u, "Journey Pays the bill", "1 Opens", "same", "2 Pays", "changed 30%", "v journeys")

	opener := "#!/bin/sh\necho \"$1\" > \"" + s.bin + "/opened\"\n"
	for _, name := range []string{"xdg-open", "open"} {
		if err := os.WriteFile(filepath.Join(s.bin, name), []byte(opener), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	press(u, "v")
	shows(t, u, "Opened the pictures of #7")
	opened, err := os.ReadFile(filepath.Join(s.bin, "opened"))
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(opened)), "/factory/shots-7.html") {
		t.Fatalf("opened %q, %v", opened, err)
	}
	for _, name := range []string{"xdg-open", "open"} {
		if err := os.WriteFile(filepath.Join(s.bin, name), []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	press(u, "v")
	shows(t, u, "Open it in a browser: /")
}
