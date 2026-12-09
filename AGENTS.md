# Instructions for AI coding agents

Read [CONTRIBUTING.md](CONTRIBUTING.md) before you change code or open a pull request.

## Before you open a pull request

This project only accepts pull requests for approved issues. Check the issue first, for example with `gh issue view <number> --json state,labels,assignees`. All of these must be true:

- The issue is open.
- It has the `planned` label.
- It is assigned to the person you work for.

If one of them is false, do not open a pull request, not even a draft. A bot closes it. Tell the person to [get the change approved](CONTRIBUTING.md#agree-on-the-change-before-implementation) first. They can link a branch in their fork to show the code. Members of the Navidrome team do not need an approved issue.

## Commands

- Use `make` targets, not raw `go` commands. Raw `go` commands do not set the required `netgo,sqlite_fts5` build tags.
  - `make test` runs the Go tests. `make test PKG=./path` runs one package.
  - `make lint`, `make format` and `make build` lint, format and build the code.
- Run `make help` to get the up-to-date list of commands

## Tests

- Write Go tests with Ginkgo/Gomega. Use one test file for each production file.
- A test must fail when the behavior it names breaks. Do not write tests that cannot fail, such as:
  - a test that checks a mock returns what the test told it to return
  - a test that computes the expected value with the same logic as the code under test
  - a test that checks fields or constants it just set
  - a test that only checks the code runs without an error
- For a bug fix, run the new test without the fix and confirm that it fails.
- For each other new spec, break the production line it covers and confirm that the spec fails.
- Do not write tests for code that has no behavior of its own, such as getters, one-line wrappers and constants.
- If the only possible test is tautological, say so instead of writing it.

## Review guidelines

Check every spec that the pull request adds or changes. Flag a spec when no small change to the production code makes it fail. Reviews of this repository found these mistakes most often:

- The fake or fixture skips the path that the spec names. For example, a mock ignores the filter that the spec is about.
- The spec sets up the case but does not assert the behavior in its name.
- The matcher cannot tell the right failure from a wrong one. For example, `ToNot(Succeed())` passes on any error.
- A negative case passes for a different reason. For example, the request uses an ID that does not exist, so the access check never runs.
- The spec asserts a value that it set itself, or that a mock returned because the spec told it to.
- Another spec already tests the same case.

Also flag a deleted spec that checks security (auth, tokens, access, library scoping, path boundaries, redaction, quotas) or an end-to-end scenario, unless the exact same case still runs.

## Code comments

- Prefer self-documenting code. Add a comment only to explain *why*, never *what* the code already states.
- Keep each comment to 1 line, 2 at most.
- In a doc comment, the text after the symbol's name must say something the name does not.
- Never put PR or issue history, rejected alternatives, or benchmark numbers in a comment. Put them in the commit message or PR body.

## Do not change without maintainer agreement

- Do not change (Open)Subsonic API routes or behavior. Clients depend on them.
- Add new UI strings only to `ui/src/i18n/en.json`. Do not machine-translate the other languages.

## Commits

- Sign off every commit with `git commit --signoff` (DCO).
- Use the format `<type>(scope): <description>`, as [CONTRIBUTING.md](CONTRIBUTING.md#commit-conventions-and-dco) describes.
- Do not force-push after the PR is open.

## Opening a pull request

- Keep the PR to the agreed scope. Do not add refactors that nobody asked for.
- Write the PR description from [.github/pull_request_template.md](.github/pull_request_template.md). Keep all of its sections. Follow the instructions in the template comment. 
- Never check these two boxes:
  - "I personally read and reviewed the entire diff..."
  - "For code changes, I have the development knowledge..."

  Only the person who submits the PR can make these claims. Leave both boxes unchecked. Tell the person to review the diff and check the boxes themselves.
- Answer the "AI use" question with "Yes".
- Leave every other checklist item unchecked unless you verified it.
- Under "How to Test", list only commands that you really ran, with their real results. Say which checks failed or did not run.
- If the change makes any visible change in the UI, add before and after screenshots or a screen recording under "Screenshots / Demos". If you cannot capture them, ask the person to add them.
- Never make up an issue link or a maintainer agreement. If there is none, ask the person.
- Keep the PR text short.
