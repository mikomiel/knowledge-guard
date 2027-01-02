# Contributing

Thank you for helping. The first part is for a first contribution. The part [For maintainers](#for-maintainers) is about merging and releases.

Much of this project is written with AI agents and reviewed before it is merged. AI-assisted contributions are welcome when you understand the change and have tested it yourself.

Everyone here follows the [code of conduct](CODE_OF_CONDUCT.md). Report vulnerabilities through the private channel in [SECURITY.md](SECURITY.md), not in a public issue.

## Your first contribution

### 1. Pick or ask

Choose an [open issue](https://github.com/mikomiel/lorecite/issues), for example one labelled [good first issue](https://github.com/mikomiel/lorecite/labels/good%20first%20issue), and write a comment that you want to work on it. For a new idea, a bug or a question, [open an issue](https://github.com/mikomiel/lorecite/issues/new/choose) first. A small fix, such as a typo, needs no issue.

### 2. Set up

You need Git, Go (`go.mod` names the version) and Python 3.12 or later. The steps below are for Linux and macOS.

Fork the repository on GitHub, clone your fork and make a branch. Then make a Python environment outside the checkout, with the versions that [ci.yml](.github/workflows/ci.yml) installs:

```sh
python3 -m venv /tmp/lorecite-venv
. /tmp/lorecite-venv/bin/activate
pip install pytest==9.2.0 ruff==0.17.4
```

### 3. Change and check

Run these from the root of the checkout:

```sh
gofmt -l .                # must print nothing
go vet ./...
go test -shuffle=on ./...
go run ./cmd/lorecite check   # links of the documentation, see lorecite.yaml
ruff check .
python3 -m pytest -q tests
go build -o /tmp/lorecite ./cmd/lorecite
/tmp/lorecite --version
```

On Linux, `go test ./...` also fails when search quality drops on the reference corpus. CI also runs `go test` with `-race` and builds the program for Linux, macOS and Windows. Its job `budgets` measures memory, latency and search quality of a release build and fails over a limit; [tests/bench](tests/bench/README.md) shows how to run it.

- A change of behavior needs a test and an update of the documentation that describes it.
- After a change of dependencies, run `go mod tidy` and commit `go.mod` and `go.sum`.
- For a change to installation, build the program and run it from outside the checkout.
- Use synthetic documents only. The repository is public, and CI scans the files, the history and the commit messages for secrets, private IP addresses, internal host names and home directory paths. Removing such a text in a later commit is not enough: rewrite the commit that added it.

### 4. Open the pull request

Open one focused pull request against `main` and include the checks that you ran. Use [Conventional Commits](https://www.conventionalcommits.org/) in the title, such as `fix: ...`, `feat: ...` or `docs: ...`. In an automatic merge, the title and the description become the commit on `main`, so write release footers such as `BREAKING CHANGE:` in the description. The automatic merge removes `Co-authored-by` lines from that text.

### What happens next

1. **First run.** Until your first pull request here is merged, GitHub does not start the workflows before a maintainer approves them. This can also apply to later pushes.
2. **Checks.** `checks`, `public-content` and `dependency-review` are required. `budgets` is not a required check, but an automatic merge waits until it is green too. After a noisy result, a maintainer runs it again or merges by hand. The workflows that run your code use no repository secrets, so a pull request from a fork misses nothing.
3. **Review.** The required status `review` waits for an approval of your latest commit. An automated reviewer, the GitHub App `ecomwizards-gandalf[bot]`, posts reviews. It runs outside this repository. It can ask for changes. Only its approval turns `review` green, so an approval from a maintainer does not replace it. If it does not react to a pull request from your fork, a maintainer handles that. Push new commits to the same branch; each new commit needs a new approval.
4. **Merge.** Your branch has to be up to date with `main`. A workflow squash-merges the pull request when the required checks pass, the automated reviewer has approved the latest commit, nobody asks for changes and you changed only `docs/`, `examples/`, `README.md` or `CHANGELOG.md`. A change of any other file, such as source code, a workflow or this page, waits for a maintainer. A pull request from an author without write access also needs an approval of the same commit from a maintainer, after the approval of the automated reviewer. A maintainer also merges every pull request from a fork.
5. **Release.** A person decides when to release. A merge alone releases nothing.

No response time is promised. Steps that need a maintainer depend on one person. If nothing happens, you are welcome to add a comment to the pull request. If a pull request receives review feedback or a follow-up question and there is no reply within 48 hours, the maintainer may take over the task to finish it in a fresh pull request (crediting you) and close the stalled pull request.

## For maintainers

### Merging

The protected branch `main` requires `checks`, `public-content`, `dependency-review` and `review`, with the branch up to date. [.github/exactmerge.toml](.github/exactmerge.toml) names the reviewer, the required checks and the paths that automation may merge; [ExactMerge](https://github.com/mikomiel/exactmerge) does the merge. After each merge, `exactmerge-advance.yml` updates one approved pull request of this repository that is behind `main`, so that its checks run again. It never approves or merges, so a release stays a decision of a maintainer. Use GitHub Issues for work beyond the pull request.

When you squash-merge by hand, take the commit title and message from the pull request title and description. GitHub's default message holds the commit messages, so a release footer in the description would be lost.

After a change of the merge policy or of a workflow, run the policy check with the ExactMerge release that merges here:

```sh
git clone https://github.com/mikomiel/exactmerge.git .policy-engine
git -C .policy-engine checkout --detach "$(sed -nE 's/.*uses: mikomiel\/exactmerge@([0-9a-f]{40}).*/\1/p' .github/workflows/exactmerge-merge.yml)"
python3 -I scripts/check_policy.py
rm -rf .policy-engine
```

### Releases

Release Please prepares a release pull request from the Conventional Commit titles. A maintainer merges it, and that merge is the only approval of a release. Before that, all jobs of [release-wheels.yml](.github/workflows/release-wheels.yml) on this pull request have to be green: they run the program on Linux, macOS and Windows, on both architectures, and the release does not repeat this. The tag then starts [release.yml](.github/workflows/release.yml): `verify` checks the tag, `wheels` builds one wheel for each platform with `scripts/build_wheels.py` and runs the program on Linux, `pypi` uploads the wheels to PyPI with trusted publishing, and `finalize` checks PyPI, attaches and attests the files, and publishes the immutable GitHub release last. Do not upload a file or publish a draft by hand. To continue a failed release, run its failed jobs again with `gh run rerun RUN_ID --failed`, which keeps the wheels that the run already built. When that run is gone, run `gh workflow run release.yml --ref vX.Y.Z`. This project has no pre-release tags: a release tag is `v` and `MAJOR.MINOR.PATCH`. The [release actions](https://github.com/mikomiel/exactmerge/blob/main/docs/release-actions.md) describe the checks and their refusals.

A pull request that changes `go.mod`, `scripts/build_wheels.py` or a release workflow also runs release-wheels.yml. It is not a required check. When you add a dependency, compare its license with `LICENSE_EXPRESSION` in `scripts/build_wheels.py`.
