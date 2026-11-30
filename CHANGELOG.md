# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.0.8] - 2026-11-30

### Added
- Serve the `terramate-best-practices` agent skill through the MCP Skills extension (`io.modelcontextprotocol/skills`): `skills/list` and `skills/get` return the skill with a manifest of SHA-256 digests, and the files are read as `skill://terramate-best-practices/...` resources
- Embed the skill (`SKILL.md` and 24 rule files) in the binary, vendored from `terramate-io/agent-skills` v1.2.1
- Add `make skills/sync` to update the vendored skill from a pinned `agent-skills` tag, and `make skills/check` to verify it
- Add support for MCP protocol revision `2026-07-28`, including `server/discover`. Earlier revisions keep working

### Changed
- Upgrade `mark3labs/mcp-go` from v0.42.0 to v1.6.0. Visible effects: `initialize` now negotiates `2025-11-25` when the client asks for it, `resources/templates/list` returns an empty list instead of "method not found", and responses to requests sent in quick succession can arrive in a different order than the requests
- Require Go 1.25.5 or later to build

### Fixed
- Fix the server not exiting when the MCP client closes stdin. Requests that are still running at that point are answered first
- Document `tmc_get_stack_preview_logs` and `tmc_get_deployment_logs` in the README, and correct the tool count

## [0.0.7] - 2026-11-05

### Added
- Add `tmc_archive_stack` and `tmc_unarchive_stack` tools to archive and restore stacks (#21)
- Add `Stacks.Update` SDK method for `PATCH /v1/stacks/{org_uuid}/{stack_id}` (#21)

## [0.0.6] - 2026-02-19

### Changed
- Change license from MPL 2.0 to MIT (#20)

## [0.0.5] - 2026-02-13

### Added
- Add self-write guard to prevent redundant credential reloads after the MCP server writes refreshed tokens back to the credential file

### Changed
- Improve log message when credential file write fails after token refresh to clarify this is expected for read-only Docker mounts
- Improve error message when `refresh_token` is missing from credential file to guide users toward running `terramate cloud login`
- Surface token refresh failure reason in 401 error responses instead of returning a generic authentication error
- Change generic unauthorized error text to credential-type-agnostic wording (`credentials are invalid or expired`)

### Fixed
- Fix JWT refresh key mismatch by aligning MCP server default Firebase IDP key with Terramate CLI and supporting `TMC_API_IDP_KEY` override

## [0.0.4] - 2026-02-12

### Added
- Add stack resources support: `tmc_list_resources` and `tmc_get_resource` tools to list and get resources per stack with filtering by status, technology, provider, type, repository, target, stack_id, policy_severity, and search

## [0.0.3] - 2025-12-11

### Added
- Add automatic JWT token refresh when API returns 401 Unauthorized
- Add file watching to automatically reload credentials when Terramate CLI updates them
- Add thread-safe credential management with mutex protection
- Add `StartWatching()` and `StopWatching()` methods for credential file monitoring
- Add comprehensive test suite for token refresh and file watching functionality
- Add test coverage for file watcher stop/restart scenarios

### Changed
- JWT credentials now automatically refresh expired tokens without user intervention
- MCP server and Terramate CLI can now safely share and update the same credential file
- Credential file updates are atomic to prevent corruption during concurrent access

### Fixed
- Fix US region endpoint from `api.us.terramate.io` to `us.api.terramate.io`
- Fix potential race condition in `waitForRefresh` method for improved context cancellation handling

## [0.0.2] - 2025-11-13

### Added
- Add JWT token authentication support for user-level credentials
- Add `--credential-file` flag to specify custom JWT credential file location
- Add `LoadJWTFromFile()` function to load credentials from `~/.terramate.d/credentials.tmrc.json`
- Add `Credential` interface for authentication abstraction
- Add `JWTCredential` implementation with automatic expiration checking
- Add `NewClientWithJWT()` convenience constructor for JWT-based authentication
- Add `NewClientWithAPIKey()` convenience constructor for API key authentication
- Add comprehensive test coverage for JWT authentication flows
- Add integration tests for MCP server with JWT credentials
- Add auto-refresh pattern for JWT tokens in AI assistant configurations (runs `terramate cloud info` before starting server)

### Changed
- Change `NewClient()` to accept `Credential` interface instead of raw API key string
- Change MCP server to auto-load JWT credentials from default location when no API key provided
- Update all tests to use new `NewClientWithAPIKey()` constructor
- Update Makefile `run`, `dev`, and `docker/run` targets to support both JWT and API key authentication
- Update Dockerfile with documentation for both authentication methods

### Security
- Add automatic JWT token expiration validation before each API request
- Add helpful error messages guiding users to refresh expired credentials

## [0.0.1] - 2025-11-01

### Added

- Initial release of Terramate MCP Server
- Model Context Protocol (MCP) server implementation for Terramate Cloud integration
- Terramate Cloud SDK with comprehensive API client
  - Stacks service for stack management
  - Drifts service for drift detection
  - Deployments service for CI/CD tracking
  - Review Requests service for PR/MR integration
  - Previews service for terraform plan debugging
  - Memberships service for organization management
- MCP Tools for AI assistants:
  - `tmc_authenticate` - Authentication and organization membership
  - `tmc_list_stacks` - List and filter stacks with pagination
  - `tmc_get_stack` - Get detailed stack information
  - `tmc_list_drifts` - List drift detection runs
  - `tmc_get_drift` - Get drift details with terraform plans
  - `tmc_list_review_requests` - List pull/merge requests
  - `tmc_get_review_request` - Get PR details with terraform plans
  - `tmc_get_stack_preview_logs` - Debug failed terraform plans
  - `tmc_list_deployments` - List CI/CD deployments
  - `tmc_get_stack_deployment` - Get deployment details
  - `tmc_get_deployment_logs` - Debug failed deployments
- HTTP client with automatic retry logic and exponential backoff
- Graceful shutdown handling for SIGINT and SIGTERM signals
- Configuration via environment variables and CLI flags
- Support for EU and US regions
- Docker support with multi-stage builds
- Comprehensive test suite with race detector and coverage
- GitHub Actions CI/CD pipeline
- Automated Docker image publishing to GitHub Container Registry
- Documentation and usage examples

[unreleased]: https://github.com/terramate-io/terramate-mcp-server/compare/v0.0.8...HEAD
[0.0.8]: https://github.com/terramate-io/terramate-mcp-server/compare/v0.0.7...v0.0.8
[0.0.7]: https://github.com/terramate-io/terramate-mcp-server/compare/v0.0.6...v0.0.7
[0.0.6]: https://github.com/terramate-io/terramate-mcp-server/compare/v0.0.5...v0.0.6
[0.0.5]: https://github.com/terramate-io/terramate-mcp-server/compare/v0.0.4...v0.0.5
[0.0.4]: https://github.com/terramate-io/terramate-mcp-server/compare/v0.0.3...v0.0.4
[0.0.3]: https://github.com/terramate-io/terramate-mcp-server/compare/v0.0.2...v0.0.3
[0.0.2]: https://github.com/terramate-io/terramate-mcp-server/compare/v0.0.1...v0.0.2
[0.0.1]: https://github.com/terramate-io/terramate-mcp-server/releases/tag/v0.0.1

