# Changelog

All notable changes to Fjolka are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). While the version is below 1.0.0, minor releases may contain breaking changes; they are called out in the release notes.

## [Unreleased]

### Added

- MusicBrainz matching: a background job (after every scan, or from Settings) fills in MusicBrainz IDs for albums, tracks and artists that the tags lack, using only confident matches. IDs from the tags are never overwritten. Artist and album pages link to MusicBrainz. Settings: `FJOLKA_METADATA_ONLINE`, `FJOLKA_MUSICBRAINZ_URL`, `FJOLKA_MUSICBRAINZ_RATE`; endpoints `GET /api/metadata/status` and `POST /api/metadata/match`.
- Logo: app icon in all three themes, logo and wordmark files, favicon and Apple touch icon; the header now shows the logo.
- Architecture and design documentation.
- Repository tooling: CI for Go and the web frontend, container image builds with Trivy scans, security checks (govulncheck, npm audit, gitleaks), CodeQL, Dependabot, issue and pull request templates.

[Unreleased]: https://github.com/Jeansy91/fjolka/commits/main
