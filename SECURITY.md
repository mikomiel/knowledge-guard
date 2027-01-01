# Security

Only the latest release and the `main` branch receive security fixes.

[Report a vulnerability privately](https://github.com/mikomiel/lorecite/security/advisories/new). Do not open a public issue or pull request for it. Include the affected version (`lorecite --version`) or commit, the impact, and the smallest steps that reproduce the problem with invented data. Never send real credentials, private documents or private host names.

## Check a release

Each [release](https://github.com/mikomiel/lorecite/releases) has the same packages as PyPI, with a signed statement of how they were built. To check it, use the [GitHub CLI](https://cli.github.com/):

```sh
gh release download --repo mikomiel/lorecite --pattern '*.whl'
for file in *.whl; do gh attestation verify "$file" --repo mikomiel/lorecite; done
```
