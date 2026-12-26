# The inventory

What the software has, for a person who does not know it: screens, API operations, jobs, journeys, and who uses what. `factory ui` shows it in its Inventory page, and shows what each pull request changes in it.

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

- Without a `pattern`, the files are OpenAPI documents. Their operations are already explained by `summary` and `description`; improve a poor one there.
- With `path`, the pattern reads the path of the file; without it, its text. `name` is built from the groups.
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
- A backticked path links the thing to its code. A pull request that changes that path lists the thing as changed, so name the folder that decides the behavior, never a broad or shared one.
- A line that starts with `Uses:` holds links that need no sentence. The screen shows them only as links.
- Say what it does, for whom and when, and what a reader would get wrong. One to four short sentences. State only what the code shows.

`factory inventory` lists what has no explanation, what is no longer in the code, and links that break. It cannot tell if an explanation is true: whoever reviews the pull request does.

## Write it for the first time

1. Write the config and run `factory inventory` until the sources find exactly what exists.
2. Take the links from the code, not from memory. When screens call the API through generated functions, follow their imports with a script.
3. Explain the external services first, then jobs and screens, then 8 to 12 journeys that cross them.
4. Hand over one pull request with no other change.

## Keep it true

A pull request that adds, removes or changes the behavior of a thing changes its explanation and links too. Run `factory inventory` before the push and fix what it lists. Put the output of `factory inventory diff` in the pull request's body.
