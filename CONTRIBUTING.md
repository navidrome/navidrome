# Navidrome Contribution Guide

Navidrome has one maintainer and limited review capacity. We welcome contributions that fit the project and remain practical to maintain. A smaller number of focused, well-understood contributions is more useful than a large volume of code that needs extensive rework.

## Support and conduct

Use [Discussions → Q&A](https://github.com/navidrome/navidrome/discussions/categories/q-a) for support. Please follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## Issues and ideas

Anyone may report a suspected bug. Search existing [open and closed issues](https://github.com/navidrome/navidrome/issues?q=is%3Aissue) and [discussions](https://github.com/navidrome/navidrome/discussions), and check the [documentation](https://www.navidrome.org/docs/) and [FAQ](https://www.navidrome.org/docs/faq/) first. Use the [bug report form](https://github.com/navidrome/navidrome/issues/new?template=bug_report.yml) for suspected defects and [Discussions → Ideas](https://github.com/navidrome/navidrome/discussions/categories/ideas) for new features or changes to intended behavior.

Describe what happened, what you expected, and why that expectation should hold. Include reproduction steps where possible, with a reference to documentation, an applicable API contract, or a previously working version. If the problem is intermittent, explain what you observed and tried. Remove credentials and private information from logs and configuration.

A reported problem may involve intended behavior, configuration, or a product decision. An open issue does not establish that a change has been accepted. Report security vulnerabilities [privately through GitHub](https://github.com/navidrome/navidrome/security/advisories/new).

## Agree on the change before implementation

**We only accept pull requests for approved issues.** An issue is approved for you when a maintainer has done both of these things:

- Added the `planned` label. This means the project wants the change.
- Assigned the issue to you. This means you are the person who will make the change.

A bot closes every other PR that comes from outside the Navidrome team. This includes drafts, small fixes, and documentation corrections.

To get a change approved:

1. **Start with the problem.** [Report the bug or share the idea](#issues-and-ideas). For an idea, wait for a maintainer's answer in the discussion. If the idea fits, the maintainer will ask you to open an issue with your plan, using the [implementation plan form](https://github.com/navidrome/navidrome/issues/new?template=implementation_plan.yml).
2. **Explain your plan in the issue.** Describe the intended behavior, the smallest scope that solves the problem, and how you will test it. Then offer to do the work. "Please assign this to me" without a plan is not enough.
3. **Show code in your fork if it helps.** You can link a branch or a compare view in the issue to discuss the implementation. This is optional, and it does not guarantee approval.
4. **Wait for the label and the assignment.** A clear bug report, a `bug` label, a maintainer confirming the bug, community support, silence, or previous merged contributions do not replace them.
5. **Open the PR.** Mention the issue number in the description, such as "Fixes #123".

**The issue author has the first choice to submit the fix**, followed by anyone who already offered in the issue. An approval covers only that issue, its agreed scope, and the person assigned to it. If you cannot continue, say so in the issue. A maintainer may assign the issue to someone else after 30 days without progress.

If the bot closed your PR, do not open another one. Follow the steps above, then ask in the issue to have the PR reopened.

For large or cross-cutting changes, agree on the design and a sequence of small, reviewable phases before implementation. Explain why the change belongs in the core, what new complexity or dependencies it introduces, and which simpler alternatives you considered. Consider existing configuration, APIs, plugins, or external tools where appropriate. Splitting a change into PRs does not remove the need to agree on the overall design and scope.

These rules do not apply to the [documentation website](https://github.com/navidrome/website), which has its own repository and accepts PRs directly.

## Review your work before opening a PR

Before opening any pull request, including a draft, you must personally read and review the entire diff and the relevant surrounding code, understand the implementation, and verify the affected behavior. This applies when an AI agent writes the code or creates the PR for you. An agent's summary or review does not satisfy this requirement. Personally review each subsequent update and verify its effects before pushing it or asking an agent to push it. A PR that looks like unreviewed AI output may be closed without review.

Check the assumptions behind the change. Explain the implementation and important tradeoffs in your own words. For code changes, personally test the affected functionality, add regression tests where practical, and report the commands run and results actually observed. Identify failures, untested cases, and limitations. If an automated test is impractical, explain why and provide manual verification steps.

Stay involved during review: answer questions, investigate feedback, and revise the work. If you need more time or cannot continue, say so. The maintainer is not committing to finish an abandoned implementation.

## AI Disclosure

AI tools may assist professional and hobbyist contributors. All code contributors must be able to personally understand, review, test, and maintain their changes, including security and performance implications; no diploma, job title, or employment is required. If you cannot assess the code yourself, report the problem instead of submitting AI-generated code. Bug reports, improvements to the [documentation website](https://github.com/navidrome/website), and [translations](#ui-strings-and-translations) remain welcome.

AI-assisted work must meet the personal full-diff review and functional testing requirements above before any PR is opened, including drafts or agent-created PRs. You remain responsible for explaining the implementation, addressing feedback, and correcting the code.

Declare whether AI was used to generate or modify submitted code or tests, draft substantive PR text, or create the PR. A simple Yes or No in the PR description is enough. Tool names, prompts, and transcripts are not required.

An AI agent must never check the personal review or development knowledge boxes in the PR template for you. A non-draft PR from an outside contributor gets the `review-attestation-missing` label and a reminder comment when the personal review box is unchecked, the PR template is missing, or a coding agent account opened the PR.

AI tools may help you draft, edit, or translate PR explanations and review replies. Review the final text before you send it, make sure you agree with it, and take responsibility for it. Do not send AI-generated text that you have not reviewed to maintainers or other contributors. Please be mindful of the maintainer's time.

## Keep the result maintainable

Prefer existing patterns and the smallest clear solution. Justify new abstractions, dependencies, configuration, and compatibility obligations. Include the documentation and tests needed to understand the behavior and change it safely later.

The maintainer must be able to understand and maintain the result without depending on your future availability. An offer to provide ongoing support does not replace this requirement. A working implementation may still be declined if its benefit does not justify its complexity or maintenance cost.

## UI strings and translations

To translate Navidrome or fix a translation, use the [localization process](https://www.navidrome.org/docs/developers/translations/) on POEditor. Do not open a PR for it.

If your approved change adds or changes UI strings, add them in English to `ui/src/i18n/en.json`. You may also add the translation for a language you speak in its file under `resources/i18n/`. Leave the other languages alone, and do not add machine translations for them. Translators update those languages on POEditor.

<a id="pull-requests"></a>

## Submitting and review

- Make sure that the issue is [approved for you](#agree-on-the-change-before-implementation). Check existing [open and closed PRs](https://github.com/navidrome/navidrome/pulls?q=is%3Apr) to avoid duplicate work.
- Use the [development environment instructions](https://www.navidrome.org/docs/developers/dev-environment/). Work on a branch in your fork.
- Complete the [PR template](.github/pull_request_template.md) with the approved issue, verification evidence, and maintenance implications. Keep each PR focused.
- Follow the [commit conventions and DCO requirements](#commit-conventions-and-dco) below.

Review and merge are discretionary. Proposals may be declined, simplified, split, or deferred. PRs that do not fit Navidrome's direction, the agreed scope, or the maintainer's capacity to maintain them may be closed without detailed code review or prolonged discussion. PRs lacking evidence or left with unresolved questions may also be closed. Agreement to pursue work does not guarantee review or merge. Please do not tag the maintainer, send private messages, or post status requests to obtain faster review.

## Commit conventions and DCO

Use this commit format: `<type>(scope): <description>`, with an optional body.

Allowed types: `feat`, `fix`, `sec`, `docs`, `style`, `refactor`, `perf`, `test`, `build`, `revert`, `chore`.

Use a relevant file or folder as the scope and a concise description. Reference the related issue when one exists, and include `BREAKING CHANGE` in the body for breaking changes. Sign off every commit using `git commit --signoff`. These requirements apply equally to AI-assisted work.
