# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [v0.6.0-pyz.4] - Unreleased

### Changed
- Number fork releases from the highest existing tag for each upstream version instead of the workflow run number.

## [v0.6.0-pyz.3] - 2026-12-16
### Added
- Added support for filtering the `/models` endpoint with only available models for the key.

### Removed
- Removed special handling for Gemini models since they're now natively supported by CPA.

### Changed
- Allow `/v1/models` now only returns models that are available for the key, instead of all models in the registry.

## [v0.6.0-pyz.1] - 2026-12-15

### Added
- Initial release of the forked version.
- Version number will be `v<upstream_version>-pyz.<fork_version>`.