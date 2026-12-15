# Repository workflow

These instructions apply to all work in this repository.

## Worktree and branch

- Never edit or commit on `main`. Preserve pre-existing user changes; do not copy unrelated changes into your worktree.
- Before starting work, fetch the latest base: `git fetch origin main`.
- Do all work in a dedicated Git worktree on a topic branch created from that freshly fetched `origin/main`. For example: `git worktree add -b <topic-branch> <worktree-path> origin/main`.
- If the current session is meant to work in that worktree, move the session there before editing. Do not reuse a stale worktree or branch without checking its base.

## Skills

- Before coding, inspect the available skills and read/invoke every skill that applies to the task. Project-local skills live in `.opencode/skills/`.
- Do not replace a requested skill workflow with an improvised one. If a required skill or tool is unavailable, report the specific blocker and do not claim verification succeeded.

## Docker and verification

- Use Docker for application builds and runtime/integration verification; follow the README's Docker Compose workflow where applicable.
- Before Compose runs, copy the local ignored `.env` from the user's primary checkout into the worktree with permissions preserved (for example, `cp -p <primary-checkout>/.env .env`). Keep it ignored and never stage or print it.
- Before starting containers, inspect the Compose configuration and understand its environment variables, persistent volumes, external API calls, and side effects. Never print or include secrets in logs, output, or PRs.
- Do not trigger real exploration, paid API calls, or mutate existing application data without explicit authorization. Use a fresh test volume for runtime verification.
- Verify dashboard/browser changes with the Playwright MCP workflow. In this repository, `playwright-cli` is the terminal interface for Playwright MCP commands; use the commands documented by the Playwright skill. Check actual DOM/image state, console errors, and network failures rather than relying on a page load or screenshot alone.
- Run the relevant automated tests and checks in addition to browser verification. Report pass/fail/blocked per check; never call an unrun or blocked test a pass.

## Test the real application

- Do not add simulation routes, demo modes, fake provider switches, or alternate app entry points for testing. This applies to tracked code and temporary local harnesses.
- Keep test doubles inside automated unit or provider-contract tests. These tests do not verify the live provider, running app, or browser. For integration tests, run the actual components at the boundary being verified.
- For end-to-end verification, start the production image locally with Docker Compose and exercise the affected path through the normal CLI, HTTP API, or browser UI, using real services where the path depends on them. Do not substitute a fixture server, inject SSE events, or script provider replies.
- If Docker, credentials, service access, or authorization is missing, report the affected check as blocked. State what actually ran and what remains unverified.

## Verification before calling work done

- Always run `go build ./...`, `go vet ./...`, and `go test ./...` after making code changes; all must pass.
- If the change touches user-facing behavior (CLI flags, dashboard, vision, model routing), run the application locally and verify end-to-end: start the server, exercise the affected path, and confirm it works as expected.
- Never claim verification succeeded if a test, build, or runtime check was not actually run or was blocked.

## Pull requests

- Before opening, marking ready, or presenting a PR, read and follow `.opencode/skills/pr-readiness/SKILL.md`. Use a draft PR to trigger CI and do not share it as ready until all required remote checks pass on the latest commit.
- All repository changes must be delivered in a PR against `main`; do not commit directly to `main` or merge a PR unless explicitly asked.
- Before opening the PR, review the complete diff, ensure it contains no unrelated user changes or secrets, run `git diff --check`, and verify the branch is based on the latest `origin/main`.
- Push the topic branch and create a PR with a concise summary and verification results. If push/PR creation is blocked by missing permissions or tooling, leave the work on the topic branch and clearly report what remains.
