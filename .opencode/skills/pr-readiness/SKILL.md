---
name: PR Readiness Gate
description: Required before opening, marking ready, or presenting any pull request in this repository. Prevents incomplete or failing PRs from being called ready.
---

# PR Readiness Gate

Use this workflow for every code or documentation change delivered by pull request. A PR is not ready just because local tests pass or because a PR URL exists.

## Before pushing

1. Fetch `origin main`; verify the topic branch is based on the latest `origin/main` and is not behind it.
2. Review the complete branch diff (`git diff origin/main...HEAD` plus staged and unstaged changes). Ensure it contains only requested work, no secrets, and no unrelated user changes.
3. Read `.github/workflows/ci.yml`. Run every applicable CI command locally, including formatting, lint/static analysis, tests, vet, and build. Also run task-specific tests and checks. Run `git diff --check`.
4. If any local check fails, fix it and rerun the failed check and affected tests. Do not push a known-failing branch as a ready PR.

## Remote CI gate

1. Push the topic branch and open a **draft PR** against `main` to trigger the repository's PR workflows. Keep the title/body accurate and include verification results. For UI changes, include a screenshot when useful and ensure its link is actually committed and renders.
2. Keep the PR in draft and do not present its link or describe it as ready while checks are queued, running, failing, or skipped unexpectedly.
3. Wait for checks with `gh pr checks <number> --watch`. Inspect failures with `gh run view <run-id> --log-failed`; fix the cause, rerun the corresponding local checks, push, and wait for the new remote run.
4. Confirm all required CI jobs pass on the latest head SHA, no required job is pending/skipped/failed, and the PR is not behind or conflicted (`gh pr view --json headRefOid,baseRefOid,mergeStateStatus,statusCheckRollup`). If the base moved, update the branch and repeat CI.
5. Review the final diff and PR body once more. Only then run `gh pr ready <number>` and share the PR link as ready.

## Blocked cases

- If a required check cannot run locally, say so and rely on the remote check; never mark a skipped check as passed.
- If remote CI, GitHub, permissions, or the check service is unavailable, keep the PR draft and report the specific blocker. Do not present it as complete.
- Do not bypass failing checks, lower coverage, or remove a check to get a green result without the user's explicit direction.
- Do not run live exploration, incur API charges, or mutate existing application data without explicit authorization. Report blocked runtime verification. Never substitute a simulation or count a unit or provider-contract test as an end-to-end run.

## Final response

Only call a PR ready after the remote CI gate is green. Report the PR link, what changed, the actual local and remote check results, and any limitations. If still blocked, say that clearly and don't label the PR ready.
