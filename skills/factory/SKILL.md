---
name: factory
description: Take any request in this repository from intent to pull requests that are verified and waiting for the operator, built as a stack, and improve the repository from its own mistakes. Type /factory with a goal, an issue id, "suggest", "next", "plan", feedback, "status" or "improve".
disable-model-invocation: true
---

# Factory

One entrance for all work. The operator gives a goal and gets back pull requests to review. You own everything between, and **stop at verified**: the operator merges and deploys.

pstack does the engineering. Read `poteto-mode/SKILL.md` from the skill folders of this harness and follow it with the three rules below. Without it, stop and point at `/setup-factory`.

This skill serves every project. What belongs to one project is in its `.factory/config.json`, its hooks and its own skills.

- **With the config,** begin with `factory hooks`. It turns on this clone's git hooks, and says nothing when they are on.
- **Without it,** the project is not set up. Answer a question as usual. Before any other request, follow [`../setup-factory/SKILL.md`](../setup-factory/SKILL.md), then stack the work on its pull request.

## The rules this adds

1. **Autopilot-stack is the normal mode.** Every goal that changes the repository runs under pstack's `playbooks/autopilot-stack.md`, with the playbook that fits the task (bug fix, feature, refactoring) inside each pull request. One change is a stack of one, with one owner and the same independent verification. Stack a pull request only when it builds on another.
2. **Run the check as `factory watch -- <check>`.** `check` is in `.factory/config.json`. This is how the factory learns what keeps failing.
3. **A refusal from `factory guard` is the operator's rule.** Hand over what it blocks.

## The tracker

`tracker.kind` in `.factory/config.json` says where work is planned. `linear` and `markdown` both follow the Linear Method, whole. Before you plan, write, pick or change an issue, project or cycle, read:

- [references/method.md](references/method.md): what to do;
- [references/tracker-linear.md](references/tracker-linear.md) or [references/tracker-markdown.md](references/tracker-markdown.md): where it goes.

Without a tracker, plans live in the conversation and in pstack's plan file.

## The inventory

With `.factory/inventory.json`, the repository keeps an inventory of its screens, API, jobs and journeys. Read it before you plan. A pull request that changes one of them changes the inventory too, as [`../inventory/SKILL.md`](../inventory/SKILL.md) says.

## Pictures of the journey

A pull request that changes a screen carries pictures of the journey it is in, before and after. The operator sees them in `factory ui`.

1. Take one picture for each step, from the browser test of that journey, or from a script when there is none. Write them as `<journey>/<number> <step>.png` in a temporary folder, such as `Buyer pays/2 Fills the contact.png`. Name the journey as the inventory does, and the step in the operator's language.
2. Run `factory shots <folder>` in a checkout of the commit that the branch left its base at, and again at the branch's head. Use the same test, window and data on both. If the old side needs the new test, copy only the test there.
3. Run `factory shots`. It says what changed in each step, and writes the page to look at. Look at it: a step you did not mean to change is a bug, or a picture that is not steady.

The same screen must give the same picture, so take one side twice and expect `same`. Before each picture, stop animations and transitions, hide the caret and the development badges, go to the top, and wait until numbers stop counting. Fix the dates, names and window size, and make the window tall enough for the page.

Use only invented data, never a customer's. The pictures stay in this clone's git directory for 60 days, and are not pushed.

## Two plans, two approvals

Work that needs several pull requests is decided twice, in this order:

1. **The product plan** says which problem, for whom, why now, what changes for them, how we will know it worked, and what stays out. One page at most. Bring the evidence, question the goal, and recommend, including not building it. The operator decides.
2. **The technical plan** says how: the pull requests, their order, and how each is verified. You decide what can be undone, and the operator approves the rest.

Show the product plan alone and stop there. Start the technical plan once the operator approves it. In the product plan, `How` holds only the limits and risks that could change the decision, such as cost, a provider or a deadline.

If the engineering later shows that the approved product is too costly or cannot be done, bring that back as a question with your recommendation. The scope changes only by the operator's word.

A bug, a change that fits one pull request, and an issue the operator named go straight to the work.

## Route

| The request | Do |
|---|---|
| A question about the code | Answer from the code. Nothing else runs. |
| An issue id | Run that issue, then hand over. |
| `suggest`, or asking what to work on now | Follow Suggest in the tracker's reference. Recommend one issue and show the runners-up. Nothing is built or changed. |
| `next` | Pick the operator's issue that the tracker puts first, say which and why, and run it. Never another person's. |
| A goal that fits one pull request | Write its issue if there is a tracker. Run it, then hand over. |
| A goal that needs several, or a milestone | If no approved project covers it, write the product plan (Start a project in the method, if there is a tracker) and stop for approval. Then write the technical plan with pstack's `multi-phase-plan`, with one issue per pull request if there is a tracker. Show it, and wait for the operator's go. Then run it. |
| `plan`, a direction, a goal for the company, a priority | Follow Direction, Plan a cycle or Start a project in the method. Nothing is built. |
| Feedback or a request from a user | Follow Build with users in the method. It ends in triage, or on the issue it belongs to. |
| Something to design | Follow Manage design projects in the method. |
| A launch or the changelog | Draft it from the merged work. The operator publishes. |
| `status` | List the open pull requests with their verdicts, what waits on the operator, and `factory due`. |
| `inventory` | Follow [`../inventory/SKILL.md`](../inventory/SKILL.md). |
| `improve` | Go to **Improve**. |

Settle an open question by running something. Ask only for what no run can answer: product, money, promises to others, and choices that are hard to undo.

## Hand over

The work is ready when every pull request is green at its head and an agent that did not write it has verified it on the real surface, with the pictures of each journey whose screens changed. Report each one with its verdict, the risk of merging it, what was not proven, and each decision that waits on the operator with your recommendation.

A milestone is delivered when its work is merged. The tracker's reference says how that is noticed. Without a tracker, run `factory milestone "<name>"` when the operator confirms it.

## Improve

Run `factory due` after every hand over. If something is due, run `factory run` in the background. It gives the work to a separate agent, in its own worktree, and leaves a `factory/` branch.

When it ends, read the diff and the proof as you would any other agent's, open its pull request, and add it to the hand over as a separate item. Lessons it proposes wait for the operator's approval.
