# Contributor instructions

Read [CONTRIBUTING.md](CONTRIBUTING.md) first. Use GitHub Issues for product work. Keep pull requests focused, run the checks in CONTRIBUTING.md, and report what you did not test. Build and test with synthetic documents only.

Before a design change, read `docs/decisions/`. If the task conflicts with an active entry, stop and ask the maintainer.

Keep deployment credentials, private infrastructure identifiers, and private documents out of source, fixtures, commit messages, and issue text. Scan the complete outgoing history before a public push.

Use the protected main branch through pull requests. An independent reviewer and the required checks must judge the current head. Never approve or merge your own pull request. The allowlist in .github/merge-guard.toml defines ordinary changes automation may merge. A maintainer handles other changes. Release publication is a separate action: do not create a tag, a package or a release by hand.

Keep configuration documented as it changes. Preserve the command line and tool contracts used by existing clients. Verify installable code from a clean environment outside the source tree.
