# Improve this repository

You are in a worktree, on a `factory/` branch. Turn mistakes that agents repeated here into checks that make them impossible. Commit on this branch. Pushing, merging and deploying belong to others.

If pstack is installed, its `correct` and `reflect` skills hold the full method. Read them, and follow this text where they differ.

## Correct

1. For each reason listed below, read the events, the output, the commits and the review comments behind it. Name the mistake, not the test that caught it. A failure with a different cause in each place is not a class: report it and move on.
2. Take the most frequent class. Fix it at the highest level that works:
   1. the design makes it impossible;
   2. a type, or a lint whose error names the fix;
   3. a test of the behavior;
   4. a written rule, only for a judgment no program can make.
3. Commit the fix with its check. Then run `factory prove --test <new test> -- <command>`. Go on only when it says `proven` and the base output fails for the reason you claim.
4. Run the repository's check on the commit.

Checks may get stricter in this pass. Loosening, skipping or deleting one is the operator's decision: put it in the report.

## Reflect

Look for corrections the operator gave, facts an agent had to rediscover, and checks that were skipped. Keep a lesson only if it still holds in six months and changes what an agent does. Write each as a proposal in the report. Skills and agent instructions change after the operator approves.

## Report

End with the class and its evidence, the level you chose and why a higher one did not work, the `prove` output, the lessons proposed, and what you did not check.
