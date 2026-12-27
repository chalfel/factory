package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func drawn(s string, width int) string {
	return ansi.Strip(strings.Join(markdown(s, width), "\n"))
}

const refund = "Before.\n\n```mermaid\nflowchart TD\n" + `  P["Refund with a new key"] --> Q{"Is one pending for this amount?"}
  Q -- no --> N["New refund"]
  Q -- "yes, accepted" --> S{"Anything left?"}
  S -->|yes| N
  S -- no --> E["422: already on its way"]
  Q -. "yes, no answer" .-> A("Finish that one") ==> T
  T["The old key gets 409 refund_taken_over"]
` + "```\n\nAfter."

func TestFlowchart(t *testing.T) {
	want := `Refund with a new key
↓ ◇ Is one pending for this amount?
├─ no → New refund
├─ yes, accepted → ◇ Anything left?
│  ├─ yes → New refund ↑
│  └─ no → 422: already on its way
└─ yes, no answer → Finish that one
   ↓ The old key gets 409 refund_taken_over`
	out := drawn(refund, 60)
	if !strings.Contains(out, want) || !strings.Contains(out, "Before.") || !strings.Contains(out, "After.") {
		t.Errorf("got:\n%s", out)
	}
	for w := 24; w < 70; w++ {
		for _, l := range markdown(refund, w) {
			if got := ansi.StringWidth(l); got > w {
				t.Fatalf("a line of %d in %d: %q", got, w, ansi.Strip(l))
			}
		}
	}
}

func TestFlowchartForms(t *testing.T) {
	for source, want := range map[string]string{
		"graph LR; ":                         "graph LR", // empty stays code
		"graph LR\na --> b --> a":            "a\n↓ b\n↓ a ↑",
		"graph LR\na --> a":                  "a\n↓ a ↑",
		"graph\na & b --> c;d --- a":         "b\n↓ c\n\nd\n│ a\n↓ c ↑",
		"graph\na <--> b\na --x c":           "├─ ↔ b\n└─ × c",
		"graph\na -->|ok| b:::hot":           "a\n↓ ok: b",
		"graph\na[x<br/>y #amp; z] --> b-c":  "x y & z\n↓ b-c",
		"graph\nsubgraph one [Bank]\na\nend": "a · Bank",
		"graph\na[\"it's (fine) ]\"] --> b":  "it's (fine) ]\n↓ b",
		"graph\na[#27;x]":                    "x",
		"graph\na@{ shape: doc }":            "a@{ shape: doc }",
		"graph\na[open --> b":                "a[open --> b",
		"sequenceDiagram\nA->>B: hi":         "A->>B: hi",
	} {
		out := drawn("```mermaid\n"+source+"\n```", 60)
		if !strings.Contains(out, want) || strings.ContainsRune(out, 0x1b) {
			t.Errorf("%q gave:\n%s\nwant:\n%s", source, out, want)
		}
	}
	// Only a block of its own is a diagram.
	if out := drawn("````md\n```mermaid\ngraph\na --> b\n```\n````", 60); !strings.Contains(out, "a --> b") {
		t.Errorf("drew an example:\n%s", out)
	}
}
