---
name: inventory
description: Build and keep the software's inventory as a graph, with its screens, API operations, jobs, external services and journeys, what each does and who uses it. Use for /inventory, to map or explain what a codebase has, to ask what depends on something, or when factory inventory lists problems.
---

# The inventory

A graph of what the software has, for a person who does not know it. The things are screens, API operations, jobs, external services and journeys; the edges say who uses what. `factory ui` shows it in its Inventory page, and shows what each pull request changes in it.

| The request | Do |
|---|---|
| Nothing, and there is no `.factory/inventory.json` | [Build it](#build-it) |
| Nothing, and there is one | Run `factory inventory` and fix what it lists |
| An area, such as `billing` | Read its code again and correct its file: explanations, edges, journeys |
| A question, such as "what breaks if I change the invoice?" | Answer from the graph. A thing's own section says what it uses; search the folder for its `` `kind name` `` to find what uses it, and follow that until a journey. Confirm in the code before you say that nothing depends on it |
| A change under way | [Keep it true](#keep-it-true) |

Without `factory` in the PATH, stop and point at https://github.com/chalfel/factory.

## The format

`.factory/inventory.json` says where things are declared:

```json
{
  "dir": "docs/inventory",
  "sources": [
    {"kind": "api", "files": "backend/api/openapi.yaml"},
    {"kind": "app", "files": "web/app/**/page.tsx", "path": true, "pattern": "^web/app/(?:\\(\\w+\\)/)*(.*?)/?page\\.tsx$", "name": "/$1"},
    {"kind": "job", "files": "worker/*.go", "pattern": "RegisterJob\\(\"(\\w+)\""}
  ]
}
```

- Without a `pattern`, the files are OpenAPI documents. Their operations are already explained by `summary` and `description`; improve a poor one there. When the documents are generated from code and most operations have no summary, explain those in the Markdown files instead: a `## api GET /path` section says what the document does not, and the code stays as it is.
- With `path`, the pattern reads the path of the file; without it, its text. `name` is built from the groups.
- Patterns are RE2, so they have no lookahead. They match across lines.
- For expo-router, strip the `(group)` folders and `index`, and let the pattern skip `_layout`, `+html` and `.web` files. Nested relative routes are a second source of the same kind, with the parent's path in `name`. A route that only redirects is not a screen.
- A source must find every thing of its kind and nothing else. Compare its count with another way of counting.

The folder `dir` holds one Markdown file per area:

```markdown
# Billing

## job dunning

Every minute, tries the overdue invoices again. When the tries end, the subscription stops.
Decided in `backend/billing/dunning/`. Charges by `external Stripe`.

Uses: `job queued_email`

## journey A renewal fails and recovers

1. `job billing` closes the period and the charge fails.
2. `job dunning` tries again.
```

- `## <kind> <name>` explains one thing. A thing of a kind that no source finds, such as a journey or an external service, exists because it is written here.
- A backticked `<kind> <name>` is a link. The other side shows it as "used by".
- A backticked path links the thing to its code. A pull request that changes that path lists the thing as changed, so name the folder that decides the behavior, never a broad or shared one. When one file serves many things, name the service that decides, or nothing.
- A line that starts with `Uses:` holds links that need no sentence. The screen shows them only as links.
- Say what it does, for whom and when, and what a reader would get wrong. One to four short sentences. State only what the code shows.

`factory inventory` lists what has no explanation, what is no longer in the code, and links that break. It cannot tell if an explanation is true: whoever reviews the pull request does.

## Build it

Work in a worktree, on a branch of its own.

1. **Nodes.** Find how the repository declares its screens, routes, jobs, workers and commands. Count what a source cannot find too: webhooks outside the OpenAPI document, loops inside a server. Each is a kind written by hand. Write the config, and run `factory inventory` until the sources find exactly what exists. If git ignores `dir`, let it through in `.gitignore`.
2. **Edges.** Take them from the code, not from memory. When screens call the API through generated functions, follow each page's imports with a script and let it write the `Uses:` lines. Follow symbols, not files: an index file that exports everything links every page to everything. What the layout or the menu calls belongs to one `shell` thing per app, not to every screen.
3. **Explanations.** External services first, because the others link to them; then jobs and screens. Read what each one runs, not only its name: comments and docs go stale. A plain read gets one sentence. When nothing calls a thing, say so in its text. In a large repository, split the areas between subagents, each with its own files and this format.
4. **Journeys.** 8 to 12 paths that explain the software end to end, as numbered steps that link the things in their true order. End-to-end tests are a good source.
5. **Second reading.** Expect a first draft to be wrong in one entry of three: the order of the steps, the service, who is told. Give every file to a reader who did not write it, a subagent if you can, who checks each entry against the code and corrects it.
6. **Check.** `factory inventory` says `ok`. Then see if `factory inventory diff` names what a change affects: commit a small one on a detached HEAD, such as a renamed route, and compare it with the commit before.
7. **Hand over** one pull request with no other change. As part of `/setup-factory`, it is one commit there. Report apart what the reading found wrong in the software, such as a job that nothing starts or a screen that nothing opens, each confirmed in the code. Fix none of it here.

## Keep it true

A pull request that adds, removes or changes the behavior of a thing changes its explanation and links too. Run `factory inventory` before the push and fix what it lists. Put the output of `factory inventory diff` in the pull request's body.
