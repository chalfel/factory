---
name: factory
description: Take any request in this repository from intent to pull requests that are verified and waiting for the operator, one self-contained pull request per issue, and improve the repository from its own mistakes. Type /factory with a goal, an issue id, the file of a plan, "suggest", "next", "plan", feedback, "status" or "improve".
disable-model-invocation: true
---

# Factory

One entrance for all work. The operator gives a goal and gets back pull requests to review. You own everything between, and **stop at verified**: the operator merges and deploys.

pstack does the engineering. Read its `poteto-mode/SKILL.md` and follow it with the three rules below. Look in this order, and take every other pstack skill from the same place:

1. **The Claude Code plugin.** `claude plugin list --json` gives the `installPath` of `pstack@cursor-plugins`. The skills are in its `skills/`. The operator types them as `/pstack:<name>`.
2. **The skill folders of this harness.**

In neither, stop and point at `/setup-factory`.

This skill serves every project. What belongs to one project is in its `.factory/config.json`, its hooks and its own skills.

- **With the config,** begin with `factory hooks`. It turns on this clone's git hooks, and says nothing when they are on.
- **Without it,** the project is not set up. Answer a question as usual. Before any other request, follow [`../setup-factory/SKILL.md`](../setup-factory/SKILL.md), then hand over its pull request. The work starts from the trunk once the operator merges it.

## The rules this adds

1. **One issue, one self-contained pull request.** See [One issue, one pull request](#one-issue-one-pull-request).
2. **Run the check as `factory watch -- <check>`.** `check` is in `.factory/config.json`. This is how the factory learns what keeps failing.
3. **A refusal from `factory guard` is the operator's rule.** Hand over what it blocks.

## One issue, one pull request

The operator reviews and merges one link per issue, and that link is complete: everything the issue needs (front end, back end, migration) and its artifacts (before and after, demo). Without a tracker, the goal is the issue.

Run every goal that changes the repository under pstack's `playbooks/autopilot-stack.md`, with the playbook that fits the task (bug fix, feature, refactoring) inside each pull request. It gives each pull request one owner and independent verification, and stops at verified. Change one thing in it: **replace its step 2, which stacks, with this section.** Every pull request branches from the trunk and targets it. Put this change in each owner's brief and each loop tick's prompt, because they read the playbook without this skill.

- **Work that needs an open pull request** waits until the operator merges it. Meanwhile, run the issues that can start, in parallel. When only waiting work is left, hand over and say which merge unblocks what.
- **A whole milestone in one pull request** is for issues that are inseparable: none can be verified or merged without the others. Tell the operator which issues and why before you start. A project always takes several pull requests, unless it is a single issue.
- **A bug already in the trunk, outside the issue's scope,** gets its own small pull request.
- **A stack** is built only when the operator asks for one. Then step 2 of the playbook applies as written. Say in the hand over that GitHub merges a stacked pull request only through `PUT /repos/{owner}/{repo}/pulls/{n}/merge-async`, since `gh pr merge` refuses it.

## The tracker

`tracker.kind` in `.factory/config.json` says where work is planned. `linear` and `markdown` both follow the Linear Method, whole. Before you plan, write, pick or change an issue, project or cycle, read:

- [references/method.md](references/method.md): what to do;
- [references/tracker-linear.md](references/tracker-linear.md) or [references/tracker-markdown.md](references/tracker-markdown.md): where it goes.

Without a tracker, plans live in the conversation and in pstack's plan file.

## The inventory

With `.factory/inventory.json`, the repository keeps an inventory of its screens, API, jobs and journeys. Read it before you plan. A pull request that changes one of them changes the inventory too, as [`../inventory/SKILL.md`](../inventory/SKILL.md) says.

## Pictures of the journey

A pull request that changes a screen carries pictures of the journey it is in, before and after. The operator sees them in `factory ui`.

1. Run the command in `shots`, in `.factory/config.json`. It walks the journeys and keeps a picture of each step. If there is none, or none of its journeys has the screen, follow [`../journeys/SKILL.md`](../journeys/SKILL.md).
2. Run it in a checkout of the commit that the branch left its base at, and again at the branch's head, both committed. If the old side needs the new test, copy only the test there.
3. Run `factory shots`. It says what changed in each step, and writes the page to look at. Look at it: a step you did not mean to change is a bug, or a picture that is not steady.

Use only invented data, never a customer's. The pictures stay in this clone's git directory for 60 days, and are not pushed.

## Two plans, two approvals

Work that needs several pull requests is decided twice, in this order:

1. **The product plan** says which problem, for whom, why now, what changes for them, how we will know it worked, and what stays out. One page at most. Bring the evidence, question the goal, and recommend, including not building it. The operator decides.
2. **The technical plan** says how: the pull requests, their order, and how each is verified. You decide what can be undone, and the operator approves the rest.

Show the product plan alone and stop there. Start the technical plan once the operator approves it. In the product plan, `How` holds only the limits and risks that could change the decision, such as cost, a provider or a deadline.

If the engineering later shows that the approved product is too costly or cannot be done, bring that back as a question with your recommendation. The scope changes only by the operator's word.

A bug, a change that fits one pull request, and an issue the operator named go straight to the work. A plan the operator brings has its own path, below.

## A plan made elsewhere

The operator plans with whatever they like: Superpowers, another skill, another tool, or by hand. The factory fits itself to that plan. It comes as a file, or as what this conversation has just settled. With a topic and no file, look where such tools write, such as `docs/superpowers/specs/` and `docs/superpowers/plans/`, and take the pair on that topic.

1. **Read all of it,** and the document it came from. A spec settles what and why; a plan settles how. What the operator decided there is decided. Do not interview again, rewrite it in another format, or ask for the product plan's approval a second time. Check it against the code as it is now, and ask only about what is missing, contradicts itself or is no longer true.
2. **Fit it to pull requests.** The plan's tasks are steps, not pull requests, and one plan can hold several issues. Ask of each part: could the operator merge it and refuse the rest, and would it be of use alone? Each part with a yes is its own pull request, however small. The steps that only make sense together share one. More than one pull request: show the cut as a short list, with the tasks in each and what waits for what, then **stop and wait for the operator's go**, before any branch or code. A single one needs no go: asking to build it was the go.
3. **Put it in the tracker,** if there is one: the project or the issue, short, with a link to the document instead of a copy of it. A spec without a plan gets its technical plan here, or from the tool that made the spec if the operator prefers.
4. **Build it under this skill.** The plan's tasks are the owner's list, with its files, names and tests. Give the verifier the spec, and what the plan says to look at in review. The plan's own way to execute, commit, branch or finish does not apply: this skill's does. The documents go in the first pull request, with the tasks that are done checked.
5. **When the code proves the plan wrong,** a detail is yours to change, and the hand over says so. A change to what the operator decided is a question.

While this skill runs, it is the process that the operator chose. Another set of skills may ask to come first in every conversation, as Superpowers does. Use what helps inside a pull request, such as its test-driven development and systematic debugging. Leave out what plans again, starts its own execution, or ends by merging. Put this in the owners' briefs.

## A tab for each work

In a pane of the Rex terminal, where `REX_BLOCK` is set, this session can hand work to others instead of doing it. The operator then talks to one session, which plans, and watches the rest in tabs.

`factory start KD-12` opens an agent in a tab of its own, in a worktree of its own, with `/factory KD-12`. It also takes the file of a plan, or a request in quotes. The focus stays here, and work that is already open is not opened twice.

- Start only what the operator asked for or approved, and only what can go now: nothing that waits for another issue.
- Before the first one, say which works you will start. Each is a whole agent, with its cost.
- The new agent knows nothing of this conversation. What it needs is in the issue or the plan: write it there first. A plan that only this computer has is read from its path here.
- Then leave it alone. It asks and hands over in its own tab. To see how it is, read its tab with `rex block capture -b <block>`; never type in it for the operator.

Outside Rex, do the work here.

## Route

| The request | Do |
|---|---|
| A plan or a spec, as a file or as what was just settled here | Follow [A plan made elsewhere](#a-plan-made-elsewhere). |
| A question about the code | Answer from the code. Nothing else runs. |
| An issue id | Run that issue, then hand over. |
| `suggest`, or asking what to work on now | Follow Suggest in the tracker's reference. Recommend one issue and show the runners-up. Nothing is built or changed. |
| `next` | Pick the operator's issue that the tracker puts first, say which and why, and run it. Never another person's. |
| A goal that fits one pull request | Write its issue if there is a tracker. Run it, then hand over. |
| A goal that needs several, or a milestone | If no approved project covers it, write the product plan (Start a project in the method, if there is a tracker) and stop for approval. Then write the technical plan with pstack's `multi-phase-plan`, with one pull request per issue. Show it, and wait for the operator's go. Then run it. |
| `plan`, a direction, a goal for the company, a priority | Follow Direction, Plan a cycle or Start a project in the method. Nothing is built. |
| Feedback or a request from a user | Follow Build with users in the method. It ends in triage, or on the issue it belongs to. |
| Something to design | Follow Manage design projects in the method. |
| A launch or the changelog | Draft it from the merged work. The operator publishes. |
| `status` | List the open pull requests with their verdicts, what waits on the operator, and `factory due`. |
| `inventory` | Follow [`../inventory/SKILL.md`](../inventory/SKILL.md). |
| `journeys` | Follow [`../journeys/SKILL.md`](../journeys/SKILL.md). |
| `improve` | Go to **Improve**. |

Settle an open question by running something. Ask only for what no run can answer: product, money, promises to others, and choices that are hard to undo.

## Hand over

The work is ready when every pull request is green at its head and an agent that did not write it has verified it on the real surface, with the pictures of each journey whose screens changed. Report each one with its verdict, the risk of merging it, what was not proven, and each decision that waits on the operator with your recommendation.

A milestone is delivered when its work is merged. The tracker's reference says how that is noticed. Without a tracker, run `factory milestone "<name>"` when the operator confirms it.

## Improve

Run `factory due` after every hand over. If something is due, run `factory run` in the background. It gives the work to a separate agent, in its own worktree, and leaves a `factory/` branch.

When it ends, read the diff and the proof as you would any other agent's, open its pull request, and add it to the hand over as a separate item. Lessons it proposes wait for the operator's approval.
