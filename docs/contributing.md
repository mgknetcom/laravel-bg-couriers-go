---
title: Contributing
weight: 6
---

- Every check runs locally, not on GitHub Actions: `make check` (Docker is the only requirement).
  Turn on the pre-push hook once with `make hooks` (`git config core.hooksPath .githooks`).
- GitHub Actions runs only for pull requests, version tags and by hand.
- A bug is fixed by first writing a test that shows it.
- A courier change keeps the rules of the package: reads retried, writes sent once, no phone
  numbers, email addresses or credentials in errors or logs, money in cents.
- Never use the long dash character in code, comments, docs or commit messages; use a hyphen, a
  colon or commas. `make check` looks for it.
- Add a line to the `Unreleased` section of `CHANGELOG.md`.

## Releases

1. Move the `Unreleased` lines of `CHANGELOG.md` to a new section `## [x.y.z] - YYYY-MM-DD`.
2. Run `make check`, commit and push.
3. Tag and push the tag: `git tag vx.y.z && git push origin vx.y.z`. The workflow runs the checks
   and creates the GitHub release with that CHANGELOG section.
