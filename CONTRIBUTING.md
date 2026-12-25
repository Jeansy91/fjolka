# Contributing to Fjolka

Thanks for your interest in Fjolka! Bug reports, ideas and pull requests are welcome.

## Before you start

- **Bugs and feature requests:** open an issue using one of the templates. For larger changes, please open an issue first so we can agree on the approach before you invest time.
- **Security issues:** do **not** open a public issue. Follow [SECURITY.md](SECURITY.md) instead.
- **No copyrighted audio** in issues, pull requests or test fixtures. Tests generate their audio fixtures with ffmpeg.
- **No credentials** (API keys, indexer or download client logins) in code, logs or screenshots.

## Development setup

The architecture is described in [docs/architecture.md](docs/architecture.md), the visual design in [docs/design.md](docs/design.md). In short:

- Backend: Go (version in `go.mod`), code in `cmd/` and `internal/`, PostgreSQL 17 with pgvector.
- Frontend: Node.js 26, Svelte 5 with Vite and Paraglide in `web/`.
- Deployment: Docker Compose (`compose.yaml`), images for amd64 and arm64.

## Guidelines

### Code

- Keep changes focused. One pull request should address one topic.
- **Performance is a feature.** Fjolka must stay fast with libraries of 70,000+ tracks and on a Raspberry Pi 5. Avoid N+1 queries, unbounded lists and large frontend dependencies.
- **Database schema changes** always go through a new migration. Never edit a migration that has already been released.
- **Every user-facing text** is translated into English and German.
- Code, comments, commit messages and documentation are written in **English**.

### Documentation

The Markdown in `docs/` is the only source. The [website](https://jeansy91.github.io/fjolka/) (`website/`, Astro Starlight) and the GitHub wiki (`scripts/wiki-sync/`) are generated from it, so never edit the wiki by hand.

- `docs/admin/` and `docs/user/` hold the guides. Every page has a German twin with the same file name in `docs/de/`; change both.
- The other files in `docs/` are reference pages in English.
- Both builds fail on dead links, anchors and images:

```bash
cd website && npm ci && npm run build
node scripts/wiki-sync/build.mjs /tmp/wiki      # from the repository root
```

- Screenshots come from a made-up demo library, see [scripts/demo](scripts/demo/README.md).

### Tests and checks

Run the checks that CI runs before opening a pull request:

```bash
# Backend
gofmt -l .
go vet ./...
golangci-lint run          # version: see .github/workflows/ci.yml
go test -p 1 ./...         # DB tests need FJOLKA_TEST_DATABASE_URL, audio tests need ffmpeg
go run golang.org/x/vuln/cmd/govulncheck@latest ./...

# Frontend
cd web
npm ci
npm run check
npm run build
```

Database tests use the database in `FJOLKA_TEST_DATABASE_URL` and **wipe its `public` schema**, so point it at a throwaway database, for example:

```bash
docker run -d --name fjolka-test-db -p 5433:5432 \
  -e POSTGRES_USER=fjolka -e POSTGRES_PASSWORD=fjolka -e POSTGRES_DB=fjolka_test \
  pgvector/pgvector:pg17
export FJOLKA_TEST_DATABASE_URL=postgres://fjolka:fjolka@localhost:5433/fjolka_test?sslmode=disable
```

They are skipped when the variable is not set. New features and bug fixes should come with tests.

### Pre-commit hooks

[pre-commit](https://pre-commit.com) runs fast checks (whitespace, YAML syntax, private keys, secrets via gitleaks, gofmt and go vet) before every commit:

```bash
pip install pre-commit && pre-commit install
pre-commit run --all-files   # optional: check the whole repository once
```

### Commits and pull requests

- Write commit messages in the imperative mood ("Add artist radio", not "Added …"), with a short summary line and an optional body explaining *why*.
- Add a line to `## [Unreleased]` in `CHANGELOG.md` for user-visible changes.
- Fill in the pull request template, link related issues and add screenshots for UI changes (light and dark mode).
- CI must be green before a pull request is merged.

## Continuous integration

| Workflow | What it checks |
| --- | --- |
| `ci.yml` | gofmt, `go mod tidy`, go vet, golangci-lint, Go tests with coverage against PostgreSQL; frontend type check and build; Android debug build, tests and lint, and on `main` and version tags the signed app for the image and the release (see [docs/android.md](docs/android.md#updates)); Docker image build with a Trivy scan; image publishing and releases |
| `website.yml`, `wiki.yml` | Build and link check of the website and the wiki pages; on `main` they publish to GitHub Pages and the GitHub wiki |
| `security.yml` | govulncheck, npm audit and gitleaks over the whole Git history, also weekly |
| `codeql.yml`, `dependency-review.yml`, `scorecard.yml` | CodeQL, vulnerable new dependencies and OpenSSF Scorecard; these need a public repository and are skipped while it is private |

Jobs for parts of the code that do not exist yet are skipped. GitHub Actions are pinned to commit SHAs and kept up to date by Dependabot, together with Go modules, npm packages and Docker images.

## Releasing

Releases follow [Semantic Versioning](https://semver.org) and are cut from `main`:

1. Move the entries under `## [Unreleased]` in `CHANGELOG.md` to a new `## [X.Y.Z] - YYYY-MM-DD` section and update the compare links at the bottom.
2. Set the same version in `web/package.json` (and `web/package-lock.json`).
3. Merge these changes, then push a tag `vX.Y.Z` on that commit (or create it from the GitHub *Releases* page).

CI then publishes the multi-arch image `ghcr.io/jeansy91/fjolka` as `X.Y.Z`, `X.Y` and `latest`, and creates the GitHub release with the changelog section as release notes. A tag with a suffix such as `v1.0.0-rc.1` becomes a pre-release.

## License

By contributing, you agree that your contributions are licensed under the [GNU Affero General Public License v3.0](LICENSE).
