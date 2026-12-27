package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// inventoryPath has a file of its own: an older factory refuses a config that
// has a key it does not know, and its guard would stop working.
const inventoryPath = ".factory/inventory.json"

type inventoryConfig struct {
	// Dir holds Markdown with a "## <kind> <name>" section for each thing.
	Dir     string   `json:"dir"`
	Sources []source `json:"sources"`
}

// source finds in the code the things of one kind that exist.
type source struct {
	Kind  string `json:"kind"` // one word, such as api, app or job
	Files string `json:"files"`
	// Pattern matches in the text of the files, or in their paths. Name is
	// built from its groups, as in "/$1". Without a pattern, the files are
	// OpenAPI documents.
	Pattern string `json:"pattern,omitempty"`
	Path    bool   `json:"path,omitempty"`
	Name    string `json:"name,omitempty"`

	files, pattern *regexp.Regexp
}

// thing is one entry of the inventory.
type thing struct {
	kind, name string
	area       string // the title of the file that explains it
	about      string // what an OpenAPI document says
	text       string // what the inventory's own file says
	file       string // where the code declares it
	line       int
	doc        string // the inventory file that explains it
	uses       []string
	usedBy     []string
	code       []string // files and folders that its text names
	print      string   // changes when the thing does
	gone       bool     // explained, but no longer in the code
}

func (t *thing) key() string { return t.kind + " " + t.name }

// links are the things around it, in the order the screen lists them.
func (t *thing) links() []string { return slices.Concat(t.usedBy, t.uses) }

type inventory struct {
	things   []*thing
	by       map[string]*thing
	problems []string
}

// tree is the files of this checkout, or of a commit.
type tree struct {
	files []string
	blobs map[string]string // of a commit: the id of each file's content
	read  func(file string) ([]byte, error)
}

func checkout(r *repo) (*tree, error) {
	list := func(args ...string) ([]string, error) {
		out, err := git(r.root, append([]string{"ls-files", "-z"}, args...)...)
		return strings.FieldsFunc(out, func(c rune) bool { return c == 0 }), err
	}
	files, err := list("--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	deleted, err := list("--deleted")
	if err != nil {
		return nil, err
	}
	missing := map[string]bool{}
	for _, f := range deleted {
		missing[f] = true
	}
	files = slices.DeleteFunc(files, func(f string) bool { return missing[f] })
	slices.Sort(files)
	return &tree{files: slices.Compact(files), read: func(f string) ([]byte, error) {
		return os.ReadFile(filepath.Join(r.root, f))
	}}, nil
}

func commitTree(r *repo, commit string) (*tree, error) {
	out, err := git(r.root, "ls-tree", "-rz", commit)
	if err != nil {
		return nil, err
	}
	t := &tree{blobs: map[string]string{}}
	for _, l := range strings.Split(out, "\x00") {
		head, file, ok := strings.Cut(l, "\t")
		if part := strings.Fields(head); ok && len(part) == 3 && part[1] == "blob" {
			t.files = append(t.files, file)
			t.blobs[file] = part[2]
		}
	}
	t.read = func(f string) ([]byte, error) {
		cmd := exec.Command("git", "cat-file", "blob", t.blobs[f])
		cmd.Dir = r.root
		return cmd.Output()
	}
	return t, nil
}

func (t *tree) has(path string) bool {
	path = strings.TrimSuffix(path, "/")
	i, found := slices.BinarySearch(t.files, path)
	if found {
		return true
	}
	// "a-b" sorts between "a" and "a/b".
	i, _ = slices.BinarySearch(t.files, path+"/")
	return i < len(t.files) && strings.HasPrefix(t.files[i], path+"/")
}

var oneWord = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// readInventoryConfig returns nil when the tree has no inventory.
func readInventoryConfig(t *tree) (*inventoryConfig, error) {
	if !slices.Contains(t.files, inventoryPath) {
		return nil, nil
	}
	data, err := t.read(inventoryPath)
	if err != nil {
		return nil, err
	}
	fail := func(format string, args ...any) (*inventoryConfig, error) {
		return nil, fmt.Errorf("%s: "+format, append([]any{inventoryPath}, args...)...)
	}
	cfg := &inventoryConfig{}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(cfg); err != nil {
		return fail("%w", err)
	}
	cfg.Dir = strings.Trim(filepath.ToSlash(cfg.Dir), "/")
	if cfg.Dir == "" || cfg.Dir == "." {
		return fail(`needs "dir", the folder of the Markdown files`)
	}
	for i := range cfg.Sources {
		s := &cfg.Sources[i]
		if !oneWord.MatchString(s.Kind) {
			return fail("kind %q must be one word, in lower case", s.Kind)
		}
		if s.files, err = glob(s.Files); err != nil {
			return fail("%w", err)
		}
		if s.Pattern == "" {
			continue
		}
		s.Name = cmp.Or(s.Name, "$1")
		if s.pattern, err = regexp.Compile("(?m)" + s.Pattern); err != nil {
			return fail("%w", err)
		}
	}
	return cfg, nil
}

// inputs are the files an inventory is read from.
func (c *inventoryConfig) inputs(t *tree) (files []string) {
	for _, f := range t.files {
		if f == inventoryPath || strings.HasPrefix(f, c.Dir+"/") && strings.HasSuffix(f, ".md") ||
			slices.ContainsFunc(c.Sources, func(s source) bool { return s.files.MatchString(f) }) {
			files = append(files, f)
		}
	}
	return files
}

func readInventory(t *tree, cfg *inventoryConfig) (*inventory, error) {
	v := &inventory{by: map[string]*thing{}}
	kinds := map[string]bool{}
	for n, s := range cfg.Sources {
		kinds[s.Kind] = true
		found := 0
		for _, f := range t.files {
			if !s.files.MatchString(f) {
				continue
			}
			list, err := s.find(t, f)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f, err)
			}
			found += len(list)
			for _, x := range list {
				v.add(x)
			}
		}
		if found == 0 {
			v.problems = append(v.problems, fmt.Sprintf("%s: source %d, of %s, finds nothing", inventoryPath, n+1, s.Kind))
		}
	}
	if err := v.explain(t, cfg.Dir, kinds); err != nil {
		return nil, err
	}
	v.link(t)
	slices.Sort(v.problems)
	return v, nil
}

func (v *inventory) add(x *thing) {
	if v.by[x.key()] == nil { // declared twice is still one thing
		v.by[x.key()] = x
		v.things = append(v.things, x)
	}
}

func (s source) find(t *tree, file string) (list []*thing, err error) {
	if s.pattern != nil && s.Path {
		if m := s.pattern.FindStringSubmatchIndex(file); m != nil {
			name := string(s.pattern.ExpandString(nil, s.Name, file, m))
			list = append(list, &thing{kind: s.Kind, name: name, file: file, line: 1, print: t.blobs[file]})
		}
		return list, nil
	}
	data, err := t.read(file)
	if err != nil {
		return nil, err
	}
	if s.pattern == nil {
		return operations(s.Kind, file, data)
	}
	for _, m := range s.pattern.FindAllSubmatchIndex(data, -1) {
		list = append(list, &thing{kind: s.Kind, name: string(s.pattern.Expand(nil, []byte(s.Name), data, m)), file: file,
			line: 1 + bytes.Count(data[:m[0]], []byte("\n")), print: string(data[m[0]:m[1]])})
	}
	return list, nil
}

// operations reads an OpenAPI document, which is YAML or JSON.
func operations(kind, file string, data []byte) (list []*thing, err error) {
	var doc struct {
		Paths yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	pairs := func(n *yaml.Node, each func(key, value *yaml.Node)) {
		if n.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(n.Content); i += 2 {
				each(n.Content[i], n.Content[i+1])
			}
		}
	}
	pairs(&doc.Paths, func(path, item *yaml.Node) {
		pairs(item, func(method, op *yaml.Node) {
			if !slices.Contains([]string{"get", "post", "put", "patch", "delete", "head", "options"}, method.Value) {
				return
			}
			var about struct{ Summary, Description string }
			if e := op.Decode(&about); e != nil {
				err = errors.Join(err, fmt.Errorf("%s %s: %w", method.Value, path.Value, e))
				return
			}
			text := strings.TrimSpace(about.Summary)
			if d := strings.TrimSpace(about.Description); d != "" && d != text {
				text = strings.TrimSpace(text + "\n\n" + d)
			}
			h := fnv.New64a()
			hashNode(h, op)
			list = append(list, &thing{kind: kind, name: strings.ToUpper(method.Value) + " " + path.Value,
				about: text, file: file, line: method.Line, print: fmt.Sprint(h.Sum64())})
		})
	})
	return list, err
}

// hashNode ignores comments, order of the file and position.
func hashNode(w io.Writer, n *yaml.Node) {
	fmt.Fprintf(w, "%d %q(", n.Kind, n.Value)
	for _, c := range n.Content {
		hashNode(w, c)
	}
	io.WriteString(w, ")")
}

var (
	section = regexp.MustCompile("(?m)^## .*$")
	entry   = regexp.MustCompile("^## ([a-z][a-z0-9-]*) (.+)$")
	fenced  = regexp.MustCompile("(?ms)^```.*?^```")
	quoted  = regexp.MustCompile("`([^`\n]+)`")
)

// explain adds what the Markdown files say. A kind that no source finds, such
// as a journey, exists because it is written there.
func (v *inventory) explain(t *tree, dir string, kinds map[string]bool) error {
	files := 0
	for _, f := range t.files {
		if !strings.HasPrefix(f, dir+"/") || !strings.HasSuffix(f, ".md") {
			continue
		}
		files++
		data, err := t.read(f)
		if err != nil {
			return err
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		area := document{text: text}.heading()
		heads := section.FindAllStringIndex(text, -1)
		for i, h := range heads {
			m := entry.FindStringSubmatch(text[h[0]:h[1]])
			if m == nil {
				continue // a heading of its own, such as "## Notes"
			}
			end := len(text)
			if i+1 < len(heads) {
				end = heads[i+1][0]
			}
			x := &thing{kind: m[1], name: strings.TrimSpace(strings.ReplaceAll(m[2], "`", ""))}
			at := fmt.Sprintf("%s:%d %s", f, 1+strings.Count(text[:h[0]], "\n"), x.key())
			if known := v.by[x.key()]; known != nil {
				if known.doc != "" {
					v.problems = append(v.problems, at+" is also in "+known.doc)
					continue
				}
				x = known
			} else {
				if x.gone = kinds[x.kind]; x.gone {
					v.problems = append(v.problems, at+" is not in the code")
				}
				v.add(x)
			}
			x.doc, x.area, x.text = f, area, strings.TrimSpace(text[h[1]:end])
		}
	}
	if files == 0 {
		v.problems = append(v.problems, dir+" has no Markdown yet, or .gitignore hides it")
	}
	return nil
}

// link reads `kind name` and `path/to/code` out of each text.
func (v *inventory) link(t *tree) {
	kinds, tops := map[string]bool{}, map[string]bool{}
	for _, x := range v.things {
		kinds[x.kind] = true
	}
	for _, f := range t.files {
		if top, _, ok := strings.Cut(f, "/"); ok {
			tops[top] = true
		}
	}
	for _, x := range v.things {
		bad := func(format string, args ...any) {
			where := x.doc
			if where == "" {
				where = fmt.Sprintf("%s:%d", x.file, x.line)
			}
			v.problems = append(v.problems, where+" "+x.key()+" "+fmt.Sprintf(format, args...))
		}
		if x.text == "" && x.about == "" {
			bad("has no explanation")
		}
		// An OpenAPI text has quotes of its own, which are not links.
		for _, m := range quoted.FindAllStringSubmatch(fenced.ReplaceAllString(x.text, ""), -1) {
			word, _, two := strings.Cut(m[1], " ")
			top, _, path := strings.Cut(m[1], "/")
			switch {
			case two && kinds[word]:
				to := v.by[m[1]]
				if to == nil {
					bad("links to `%s`, which does not exist", m[1])
				} else if to != x && !slices.Contains(x.uses, m[1]) {
					x.uses = append(x.uses, m[1])
					to.usedBy = append(to.usedBy, x.key())
				}
			case path && !two && tops[top]:
				if !t.has(m[1]) {
					bad("names `%s`, which does not exist", m[1])
				} else if !slices.Contains(x.code, m[1]) {
					x.code = append(x.code, m[1])
				}
			}
		}
	}
}

// change is what a pull request does to one thing.
type change struct {
	sign string // + new, - gone, ~ itself or its code changed
	*thing
}

// inventoryDiff compares two commits. Both are read with the later config, or
// a new source would look like many new things.
func inventoryDiff(r *repo, from, to string) ([]change, error) {
	now, err := commitTree(r, to)
	if err != nil {
		return nil, err
	}
	cfg, err := readInventoryConfig(now)
	if cfg == nil {
		return nil, err
	}
	was, err := commitTree(r, from)
	if err != nil {
		return nil, err
	}
	current, err := readInventory(now, cfg)
	if err != nil {
		return nil, err
	}
	if _, had := was.blobs[inventoryPath]; !had {
		return []change{{"+", &thing{kind: "inventory", name: "of " + plural(len(current.things), "thing")}}}, nil
	}
	old, err := readInventory(was, cfg)
	if err != nil {
		return nil, err
	}
	var touched []string
	for _, side := range [][2]*tree{{was, now}, {now, was}} {
		for f, blob := range side[0].blobs {
			if side[1].blobs[f] != blob {
				touched = append(touched, f)
			}
		}
	}
	var out []change
	for _, x := range current.things {
		before := old.by[x.key()]
		switch {
		case x.gone:
		case before == nil || before.gone:
			out = append(out, change{"+", x})
		case before.print != x.print || before.text != x.text || slices.ContainsFunc(x.code, func(c string) bool {
			c = strings.TrimSuffix(c, "/")
			return slices.ContainsFunc(touched, func(f string) bool { return f == c || strings.HasPrefix(f, c+"/") })
		}):
			out = append(out, change{"~", x})
		}
	}
	for _, x := range old.things {
		if after := current.by[x.key()]; !x.gone && (after == nil || after.gone) {
			out = append(out, change{"-", x})
		}
	}
	return out, nil
}

// pullChanges is what an open pull request does to the inventory. Its commits
// are brought into git's store, and no branch of this clone moves.
func pullChanges(r *repo, p *openPull) ([]change, error) {
	base, err := pullBase(r, p)
	if err != nil {
		return nil, err
	}
	return inventoryDiff(r, base, p.Commit)
}

// pullBase is the commit the pull request left its base at. It brings that
// one and the head into this clone.
func pullBase(r *repo, p *openPull) (string, error) {
	data, err := r.api(p, "/compare/"+url.PathEscape(p.Base)+"..."+p.Commit+"?per_page=1")
	if err != nil {
		return "", err
	}
	var from struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"merge_base_commit"`
	}
	if err := json.Unmarshal(data, &from); err != nil {
		return "", err
	}
	ctx, stop := context.WithTimeout(context.Background(), time.Minute)
	defer stop()
	cmd := exec.CommandContext(ctx, "git", "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--refmap=", "origin",
		from.Commit.SHA, fmt.Sprintf("refs/pull/%d/head", p.Number))
	cmd.Dir = r.root
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -oBatchMode=yes")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("git fetch: %s", cmp.Or(strings.TrimSpace(string(out)), err.Error()))
	}
	return from.Commit.SHA, nil
}

func (c change) String() string {
	out := c.sign + " " + c.key()
	if n := len(c.usedBy); n > 0 {
		out += "  used by " + strings.Join(c.usedBy[:min(n, 3)], ", ")
		if n > 3 {
			out += fmt.Sprintf(" and %d more", n-3)
		}
	}
	return out
}

func inventoryCommand(r *repo, args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "diff" && len(args) <= 3 {
		base, head := r.cfg.Base, "HEAD"
		if len(args) > 1 {
			base = args[1]
		}
		if len(args) > 2 {
			head = args[2]
		}
		from, err := git(r.root, "merge-base", base, head)
		if err != nil {
			return err
		}
		list, err := inventoryDiff(r, from, head)
		if err != nil {
			return err
		}
		for _, c := range list {
			fmt.Fprintln(out, c)
		}
		if len(list) == 0 {
			fmt.Fprintln(out, "the inventory is the same in the commits; what is not committed does not count")
		}
		return nil
	}
	if len(args) > 0 {
		return errors.New("usage: factory inventory [diff [<base> [<commit>]]]")
	}
	t, err := checkout(r)
	if err != nil {
		return err
	}
	cfg, err := readInventoryConfig(t)
	if err != nil {
		return err
	}
	if cfg == nil {
		return errors.New("no " + inventoryPath + " yet; /inventory in your agent writes it")
	}
	v, err := readInventory(t, cfg)
	if err != nil {
		return err
	}
	for _, p := range v.problems {
		fmt.Fprintln(out, p)
	}
	var kinds []string
	many := map[string]int{}
	for _, x := range v.things {
		if many[x.kind]++; many[x.kind] == 1 {
			kinds = append(kinds, x.kind)
		}
	}
	for i, k := range kinds {
		kinds[i] = fmt.Sprintf("%d %s", many[k], k)
	}
	fmt.Fprintf(out, "factory: %s: ", strings.Join(kinds, ", "))
	if n := len(v.problems); n > 0 {
		fmt.Fprintln(out, plural(n, "problem"))
		return exit(1)
	}
	fmt.Fprintln(out, "ok")
	return nil
}
