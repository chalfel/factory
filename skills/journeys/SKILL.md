---
name: journeys
description: Make a project take a picture of each step of its user journeys, so a pull request that changes a screen shows before and after in factory ui. Use for /journeys, to add a journey or repair one, or when the pictures show changes nobody made.
---

# Pictures of the journeys

One command walks a journey in the real app and keeps a picture of each step. `factory shots` then compares a branch with the commit it left its base at. This skill builds that command, once per project, and adds journeys to it.

| The request | Do |
|---|---|
| Nothing, and `shots` in `.factory/config.json` is empty | [Build it](#build-it) |
| Nothing, and there is a command | Run it twice on one commit and compare. Fix what is not `same` |
| A journey | Add its steps, and [prove it](#prove-it) |

Without `factory` in the PATH, stop and point at https://github.com/chalfel/factory. In a project without screens, say so and stop.

## Build it

Work in a worktree, on a branch of its own.

1. **Find what already walks the app.** In this order: a browser or device test of the journey, a script that takes screenshots, the way the project runs its app for a check. Extend the first that exists, after running it unchanged: if it is already broken, repair it and report that apart. Write a new script only when there is none, with the browser tool the project already has.
2. **Find what feeds it.** The app needs data that is invented and the same in every run: a mock of the API, fake providers, or a seeded database. Never point it at a shared, staging or production system, and never at an account of a real person. If only a live stack exists, say what is missing and stop.
3. **Choose the journeys.** Start with one, the path that earns the money or that most users take. Name it as the inventory does. If no inventory names it, choose a name in the operator's language, such as `Buyer pays by a link`. Take 3 to 8 steps, each a screen where the person sees or decides something, named by what they do: `Fills the contact`, not `/checkout/2`. Include the error they are most likely to meet. If most users are on phones, use a phone's window.
4. **Take the pictures.** After the assertion that the step arrived, never after a fixed wait. A step that does not arrive fails the run: a missing picture must not pass as a removed step. If a screen is empty in the invented data, add data or start from another screen. Hold each one [steady](#steady-pictures).
5. **Make it one command.** It walks the journeys, writes `<journey>/<number> <step>.png` in a new temporary folder and ends with `factory shots <folder>`, then deletes the folder. Put it where the project keeps its commands and set it as `shots` in `.factory/config.json`, as one line for the shell. If it extends a test, the test without the pictures runs as before.
6. **Prove it**, then hand over.

Write in the project's guide to its tests, in a few lines: the command, what must be running, and how to add a journey.

## Steady pictures

The same screen must give the same picture, or every pull request shows changes nobody made. Before each picture:

- stop animations and transitions, and hide the caret and development badges;
- go to the top, and wait for fonts, for images, and until the page's markup, not only its text, stops changing. Numbers that count up and icons that spring into place are still moving when the text looks ready.

And in every run:

- the same window, tall enough for the page, the same language, time zone and pixel ratio;
- a fixed clock, when the page shows today, a time or how long ago. Freeze the browser's clock, and keep its timers running. A real sign-in needs the real time, so freeze it after that and do not reload. Choose a day after the invented data, so nothing reads `Today`;
- fixed names, e-mails and numbers. A test that makes unique ones, with a timestamp or a random id, uses fixed ones when it takes pictures;
- a stub for each script that comes from another company, such as a bank picker or a chat. A picture must not depend on their network.

Fix the cause. Do not raise the tolerance, and do not paint over a part of the screen that the reader needs.

## Prove it

1. Commit before the first run, even a trial: pictures are kept under the commit that is checked out. On a detached checkout, run the command, commit `"base": "HEAD~1"` in `.factory/config.json`, and run it again. Each commit now compares with the one before it. Every step says `same`.
2. Change one visible word in a step, in a commit you throw away, and run it again. That step says `changed`, and the steps that do not show the word say `same`. `changed <1%` is a change. If all say `same`, the server still has the old code: restart or rebuild it after each commit.
3. Open the page that `factory shots` writes and look at every picture. A spinner, an empty list or an error that the step is not about is a failed step.
4. Run the project's own tests that you touched, as they ran before.

A run you could not do here is not proven. Say which, and why.

## Hand over

One pull request with the command, its journeys and the lines in the guide. As part of `/setup-factory`, it is one commit there. Attach no picture to the repository. This pull request has no pictures from before, because its base lacks the command; the next one does, once someone runs the command on the base too. Report what `factory shots` said in both proofs, and apart, what the walk found wrong in the app. Fix none of it here.
