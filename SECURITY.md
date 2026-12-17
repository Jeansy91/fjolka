# Security Policy

Fjolka runs on your own server, holds your users' accounts and listening history, and talks to indexers and download clients on your behalf. Security reports are taken seriously.

## Reporting a vulnerability

Please **do not** report security vulnerabilities through public GitHub issues, discussions or pull requests.

Instead, use GitHub's [private vulnerability reporting](https://github.com/Jeansy91/fjolka/security/advisories/new) for this repository. Please include:

- a description of the issue and its impact,
- steps to reproduce or a proof of concept,
- the affected version (image tag or commit).

You can expect an initial response within a few days. Once the issue is confirmed, a fix will be prepared and released, and you will be credited in the advisory unless you prefer otherwise.

## Supported versions

Only the latest release and the current `main` branch receive security fixes.

## Security tooling

The repository is continuously checked with:

- **govulncheck** for Go modules and the Go standard library, and **npm audit** for the frontend's runtime dependencies.
- **gitleaks** over the whole Git history, in CI and in the pre-commit hooks.
- **golangci-lint** with gosec rules on every pull request.
- **Trivy** scans of the container image; fixable critical and high findings fail the build.
- **Dependabot** updates for Go modules, npm packages, Docker images and GitHub Actions (which are pinned to commit SHAs).
- **CodeQL**, **dependency review** and **OpenSSF Scorecard** once the repository is public.

## Recommendations for operators

- Do not expose Fjolka directly to the internet without TLS. Put it behind a reverse proxy with HTTPS, or reach it through a VPN.
- Keep the PostgreSQL port unpublished and use a long random database password.
- Mount your music library read-only unless you use the download and import features.
- Pin image versions and update regularly.
