package main

import (
	"slices"
	"strings"
	"testing"
)

const inventoryCfg = `{"dir":"docs/inventory","sources":[
 {"kind":"api","files":"api.yaml"},
 {"kind":"app","files":"web/**/page.tsx","pattern":"^web/(?:\\(\\w+\\)/)*(.*?)/?page\\.tsx$","path":true,"name":"/$1"},
 {"kind":"job","files":"worker.go","pattern":"span: \"worker\\.(\\w+)\""}]}`

func newInventory(t *testing.T) sandbox {
	s := makeSandbox(t, `{"base":"main"}`)
	s.write(inventoryPath, inventoryCfg)
	s.write("api.yaml", "paths:\n  /invoices/{id}:\n    parameters: []\n    get:\n      summary: One invoice\n      description: With `web/gone.ts` and its lines.\n    post: {summary: Pay it}\n")
	s.write("web/(in)/invoices/[id]/page.tsx", "x\n")
	s.write("web/page.tsx", "x\n")
	s.write("worker.go", "{span: \"worker.dunning\"},\n{span: \"worker.dunning\"},\n")
	s.write("lib/pay/card.go", "x\n")
	s.write("docs/inventory/billing.md", "# Billing\n\nHow it charges.\n\n## Notes\n\nNot a thing.\n\n"+
		"## journey Pay an invoice\n\n1. Opens `app /invoices/[id]`.\n2. Pays by `api POST /invoices/{id}`.\n\n"+
		"## app /invoices/[id]\n\nShows it, from `api GET /invoices/{id}`. A `made up` word is only text.\n\n"+
		"## app /\n\nThe start.\n\n## job `dunning`\n\nCharges again, in `lib/pay/`, with `external Stripe`.\n\n```sh\n`job nothing`\n```\n\n"+
		"## external Stripe\n\nCards.\n")
	s.commit()
	return s
}

func TestInventory(t *testing.T) {
	t.Parallel()
	s := newInventory(t)
	s.want("factory inventory", 0, "factory: 2 api, 2 app, 1 job, 1 journey, 1 external: ok")
	r, err := openRepo(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	tr, _ := checkout(r)
	cfg, _ := readInventoryConfig(tr)
	v, err := readInventory(tr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	x := v.by["app /invoices/[id]"]
	if x.area != "Billing" || !slices.Equal(x.uses, []string{"api GET /invoices/{id}"}) || !slices.Equal(x.usedBy, []string{"journey Pay an invoice"}) {
		t.Errorf("%+v", x)
	}
	if get := v.by["api GET /invoices/{id}"]; get.line != 4 || !strings.HasPrefix(get.about, "One invoice\n\nWith") {
		t.Errorf("%+v", get)
	}
}

func TestInventoryProblems(t *testing.T) {
	t.Parallel()
	doc := "docs/inventory/more.md"
	for name, c := range map[string]struct{ file, text, want string }{
		"unexplained":       {"web/new/page.tsx", "x\n", "web/new/page.tsx:1 app /new has no explanation"},
		"empty":             {doc, "## external Wise\n", "external Wise has no explanation"},
		"gone":              {doc, "## app /old\n\nWas here.\n", doc + ":1 app /old is not in the code"},
		"twice":             {doc, "\n## external Stripe\n\nAgain.\n", doc + ":2 external Stripe is also in docs/inventory/billing.md"},
		"broken link":       {doc, "## external Wise\n\nFrom `job payout`.\n", "links to `job payout`"},
		"broken path":       {doc, "## external Wise\n\nIn `lib/wise.go`.\n", "names `lib/wise.go`"},
		"a dead source":     {"worker.go", "\n", "source 3, of job, finds nothing"},
		"an ignored folder": {".gitignore", "docs/\n", ".gitignore hides it"},
		"an unknown key":    {inventoryPath, `{"dir":"x","source":[]}`, "unknown field"},
		"a kind of words":   {inventoryPath, `{"dir":"x","sources":[{"kind":"API route","files":"x"}]}`, "one word"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newInventory(t)
			s.write(c.file, c.text)
			if c.file == ".gitignore" {
				s.git("rm", "-rq", "--cached", "docs")
			}
			s.want("factory inventory", 1, c.want)
		})
	}
	s := newInventory(t)
	s.git("rm", "-q", "--cached", "web/page.tsx") // still there, not ignored
	s.want("factory inventory", 0, "ok")
	s.want("rm web/page.tsx; factory inventory", 1, "app / is not in the code")
	makeSandbox(t, `{}`).want("factory inventory", 1, "no .factory/inventory.json yet")
}

func TestInventoryDiff(t *testing.T) {
	t.Parallel()
	s := newInventory(t)
	s.want("factory inventory diff", 0, "the inventory is the same")
	s.git("switch", "-qc", "feat")
	s.write("lib/pay/card.go", "changed\n")
	s.write("value", "changed\n")
	s.write("api.yaml", "# moved down\n\npaths:\n  /invoices/{id}:\n    get:\n      summary: One invoice\n      description: With `web/gone.ts` and its lines.\n      security: []\n    post: {summary: Pay it}\n  /refunds:\n    post: {summary: Refund}\n")
	s.git("rm", "-q", "web/page.tsx")
	s.commit()
	s.want("factory inventory diff | tr '\\n' ';'", 0,
		"~ api GET /invoices/{id}  used by app /invoices/[id];+ api POST /refunds;~ job dunning;- app /;")

	// The pull request that adds the inventory does not change what it explains.
	s.git("switch", "-qc", "without", "main")
	s.git("rm", "-qr", "docs", inventoryPath)
	s.commit()
	s.git("switch", "-qc", "with")
	s.git("checkout", "-q", "main", "--", "docs", inventoryPath)
	s.commit()
	s.want("factory inventory diff without | tr '\\n' ';'", 0, "+ inventory of 7 things;")
}
