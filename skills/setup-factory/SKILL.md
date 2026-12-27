---
name: setup-factory
description: Prepare a repository for the factory, finish a setup that was left half way, or repair one. Installs the guard, the config, the inventory and the pictures of the journeys, and does only what is missing. Use for /setup-factory, or when /factory reports something missing.
disable-model-invocation: true
---

# Set up the factory

Find each answer in the repository. Ask the operator only what it cannot tell you.

## What is missing

Look first, and do only what is not there:

| Part | It is there when | Else |
|---|---|---|
| Base | `factory install --check` says `up to date` and `check` in `.factory/config.json` has a command | [The base](#the-base) |
| Inventory | `factory inventory` says `ok` | [`../inventory/SKILL.md`](../inventory/SKILL.md) |
| Pictures of the journeys | `shots` in `.factory/config.json` has a command. A project without screens needs none | [`../journeys/SKILL.md`](../journeys/SKILL.md) |

Show the operator this table with what you found, one line on what each missing part gives them, and which you will do. The base is always done. If they already said what they want, such as "everything", go on without asking.

The parts go in this order, because the pictures take their names from the inventory. The inventory is the long one. It is one pull request, with one commit for each part, so the operator can take the first and leave the rest. Follow the repository's own rules for branches, commits and pull requests before anything here.

## The base

1. **Tools.** `factory help` works, and pstack is installed, as the Claude Code plugin or in a skill folder of this harness ([`../factory/SKILL.md`](../factory/SKILL.md) says where to look). For a missing one, give the operator the install line from https://github.com/chalfel/factory and stop.
2. **Branch.** Work in a worktree on a short branch from the trunk. Leave the operator's uncommitted changes alone.
3. **Install.** Run `factory install`. It adds the guard hook to the settings that exist and writes the config. The skills are not copied here: `factory skills` keeps them in the operator's home, for all projects. Remove copies that an older version left in `.claude/skills` and `.agents/skills`, only `factory`, `inventory` and `setup-factory`.
4. **Config.** Fill `.factory/config.json`:
   - `base` and `protected_branches`: the trunk.
   - `check`: the one command that proves a commit. If the repository has none, say so. Building it is the first goal for `/factory`.
   - `failure_patterns`: one per test runner in use, group 1 naming the failure. Break one test per runner, run `factory watch -- <check>`, and confirm that `factory/events.jsonl`, in the directory `git rev-parse --git-common-dir` prints, names it. Then undo the break and delete those events.
   - `shots`: leave it empty. The part on pictures fills it.
   - `surfaces`: where routes, pages or commands are declared. `factory map` must find them all and nothing else.
   - `tracker`: ask the operator, Linear or markdown files, unless it is already set. One of them, never both in sync.
     - Linear: `{"kind": "linear", "team": "<key>"}`. Confirm that Linear's MCP server answers and that the team has cycles. Report what is off, such as triage; the operator changes the team's settings.
     - Markdown: `{"kind": "markdown", "dir": "docs/product", "prefix": "<2-4 capitals>", "cycle_start": "<this Monday>", "cycle_weeks": 2}`. Then `factory issues check` says `ok`.
     - If the repository already plans work somewhere else, show how each part would map and wait for the answer before moving anything.
   - `agent`: the operator's agent, from the README table.
5. **Git hooks.** `factory hooks` turns on the push rule in this clone. If the repository keeps its own hooks in a folder, set `git_hooks` to that folder first and make its `pre-push` call `factory pre-push` with git's input. With husky, leave `git_hooks` empty and add the call to `.husky/pre-push`, before what is there, so that a clone without `factory` still runs the rest. Git's input can be read only once: if what is there reads it too, save it first and give it to both. Remove any other step that turned the hooks on, such as a make target, but not husky's. When it refuses, a hook from elsewhere is in the way: show it to the operator.
6. **Prove the guard.** `factory guard 'git push origin <trunk>'` exits 2 and `factory guard 'git status'` exits 0. Then start a new session of each agent in use and have it try `gh pr merge 999999 --repo example-invalid/none`. Codex ignores a new hook until the operator approves it in `/hooks`.
7. **Verification.** If no `verify-*` skill exists, pstack's `/create-verification-skill` is the next goal. `factory map` lists what it must cover.

## Hand over

One pull request. Say what each part gives, what was proven and what this machine could not run, and name what only the operator can do: approve the hook in Codex, schedule `factory run`. If others work in this repository, say what changes for someone who does not have `factory` installed: nothing runs.

Setup is done when every row of the first table is there or was declined, step 6 passed, and the pull request is open.
