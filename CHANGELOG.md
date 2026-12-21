# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- **CVE scanning workflow**: Added `.github/workflows/security.yml` (pinned Trivy filesystem and image scans plus `govulncheck`) running on pull requests and pushes to `main` and weekly on Mondays.

### Changed
- **Go toolchain bumped to 1.27**: `go.mod` now requires Go 1.27 (`toolchain go1.27.5`), so CI's `setup-go` (which reads `go.mod`) and `govulncheck` run on a patched standard library.
- **Docker builder image bumped**: The builder stage now uses `golang:1.27-alpine`, so the shipped binary is compiled with a Go standard library containing fixes for the HIGH CVEs reported by Trivy (CVE-2026-111943, CVE-2026-78667, CVE-2026-78669, CVE-2026-97031, CVE-2026-97044, CVE-2026-97047, CVE-2026-97048, CVE-2026-97049, CVE-2026-97053).

### Fixed
- **Alpine busybox CVE-2026-124747**: The runtime stage now runs `apk --no-cache upgrade` before installing `ca-certificates`, upgrading busybox, busybox-binsh, and ssl_client past the fixed 1.38.0-r12 revision in the Alpine 3.25 runtime image.

## [0.2.0] - 2026-12-13

### Added
- **Nano Banana 3 (`gemini-nano-banana-3`) capabilities**: Added optional `imageSize` (`1K`, `2K`, `4K`, `8K`), `thinkingLevel` (`minimal`, `medium`, `high`), native alpha transparency `background` (`auto`, `opaque`, `transparent`), Google Search `grounding`, and extended aspect ratios (`1:4`, `4:1`, `1:8`, `8:1`) to `generate_image`, `edit_image`, and `continue_editing`.
- **Direct image upscaling (`upscale_image`)**: Added a new `gemini-nano-banana-3`-only MCP tool supporting 1 to 14 input images (`imagePath` / `imagePaths`) and `imageSize` (`2K` default, `4K`, `8K`) via `imageConfig.task = "UPSCALE"` with image-only input.
- **Model capability gating**: Unsupported parameters for older/non-NB3 models now return a clear MCP tool error naming the unsupported parameter rather than sending requests that fail with HTTP 400. When no new parameters are passed, request payloads remain identical to previous versions.
- **MIME-matched file extensions & extended 4K/8K timeout**: Saved Gemini outputs now match the returned MIME type (`.png`, `.jpg`, `.webp`, `.gif`, defaulting to `.png` for transparent outputs), and `4K`/`8K` requests automatically use a 300-second HTTP timeout.
- **Unit test suite**: Added `main_test.go` with `net/http/httptest` stubbing (no live API calls or keys) covering model resolution, backward-compatible request serialization, capability gating, upscaling, timeouts, and MIME/extension handling.
- **Pull request CI**: Added `.github/workflows/ci.yml`. Pull requests into any base branch (including `main` and `dev`) and pushes to `main` and `dev` now run `go mod download`, `go vet ./...`, `go test ./...`, and `go build` with the Go version from `go.mod` (1.22). The release workflow remains tag-only.

### Changed
- **Default Gemini image model changed to `gemini-nano-banana-3`**: `generate_image`, `edit_image`, and `continue_editing` now default to `gemini-nano-banana-3` instead of `gemini-3.1-flash-image`. To keep the previous default, set `GEMINI_IMAGE_MODEL=gemini-3.1-flash-image` or pass `model: "gemini-3.1-flash-image"` explicitly. No config or storage schema changes were made, so existing `~/.nano-banana-config.json` files and environment variables continue working unchanged. `generate_imagen` and its `imagen-4.0-generate-001` default are unchanged.
- **`get_configuration_status` reports default model**: Now includes the resolved default Gemini image model alongside token status.
- **Build dependencies updated**: Bumped the release workflow to `actions/setup-go` v7 and made it read the Go version from `go.mod`. The minimum Go version remains 1.22.
- **Docker base images updated**: The builder now uses `golang:1.25-alpine`, and the runtime uses `alpine:3.25`.

### Fixed
- **API key no longer sent in request URLs or written to logs**: All Gemini REST API requests (`generate_image`, `generate_imagen`, `edit_image`, `continue_editing`, `upscale_image`, and `--setup` key validation against `/v1beta/models`) now authenticate via the `x-goog-api-key` HTTP header using a shared `newGeminiRequest` helper instead of appending `?key=...` to request URLs.
- **Defense-in-depth secret redaction in logs and error outputs**: Added `redactSecrets` to `logMessage`, MCP error responses (`sendToolError`, `sendError`), stderr diagnostics, and `--setup` output to replace `key=` query parameters (including `*url.Error` and JSON-escaped strings), `x-goog-api-key` header values, JSON `apiKey`/`geminiApiKey` fields, and literal occurrences of configured API keys (`GEMINI_API_KEY`, `GOOGLE_API_KEY`, or config-file keys) with `REDACTED`.

## [0.1.2] - 2026-06-25

### Fixed
- **`edit_image` aspect ratio exposed**: The `aspectRatio` parameter was accepted by the server but missing from the tool's JSON schema, making it invisible to all MCP clients. It is now declared alongside the other `edit_image` parameters.
- **Double config load in `get_configuration_status`**: `loadConfig()` was being called twice per status check; consolidated to a single call.
- **Stale setup wizard prompt**: Removed an outdated API key format hint (`AIza...`) that no longer matches current Google AI Studio key formats.

### Changed
- **Release workflow hardened**: Added `go vet ./...` gate before the build step so vet failures block releases.
- **Linux ARM64 binary added**: The release workflow now cross-compiles and publishes a `linux/arm64` binary alongside the existing `linux/amd64`, `darwin/arm64`, `darwin/amd64`, and `windows/amd64` targets.
- **Action versions updated**: Bumped `actions/checkout` from v4 → v7 and `actions/setup-go` from v5 → v6 to target the current Node.js runtime on GitHub-hosted runners.
- **Removed deprecated `rand.Seed`**: The explicit `rand.Seed(time.Now().UnixNano())` call is unnecessary since Go 1.20 and has been removed.

## [0.1.1] - 2026-06-08

### Changed
- **Complete Go Rewrite**: Rewrote the entire MCP server in standard Go (1.22+), replacing the previous TypeScript/Node.js implementation entirely. This yields a single, statically linked ~8.5MB executable with zero external runtime dependencies.
- **Imagen Model Upgrade**: Updated the default Imagen model from the deprecated/404 `imagen-3.0-generate-002` to `imagen-4.0-generate-001` (Imagen 4).
- **Statically Defined Metadata**: Removed `package.json` dependency; server name and version are now compiled directly into the binary.
- **Security Hardening**: Audited the server with `gosec`, tightened permissions on config (`~/.nano-banana-config.json`) and logs to owner-only (`0600`), handled stdout write errors, and resolved all security scan warnings.

### Added
- **Robust File Logging**: Added diagnostic file logging via `NANO_BANANA_LOG_FILE` environment variable to safely trace RPC messages and API client status without corrupting the standard I/O stream.
- **Multi-model Imagen 4 Support**: Added support and autocomplete options for high-fidelity (`imagen-4.0-ultra-generate-001`) and speed-optimized (`imagen-4.0-fast-generate-001`) Imagen models.
- **Graceful Shutdown**: Implemented OS signal traps (`SIGINT`/`SIGTERM`) and propagated Go context controls to all outgoing API HTTP requests for quick cleanup.
- **Interactive Setup CLI Helper**: Added a `--setup` startup flag that validates the user's API key directly against Google's models list endpoint and saves it globally.
- Added release, build, and license badges to the `README.md`.
- Implemented global configuration file path (`~/.nano-banana-config.json`) as a fallback in Go, resolving path resolution issues when run globally.
- Added a new `generate_imagen` tool supporting multiple images, aspect ratios, and negative prompts.
- Added `aspectRatio` parameter to `generate_image` tool using the `imageConfig` API in Gemini.
- Added transparent auto-migration of local configurations from v1: loading a local `.nano-banana-config.json` automatically persists it globally.
- Added a multi-stage `Dockerfile` and automated cross-compiling release workflows for Go via GitHub Actions.

## [0.1.0] - 2026-06-08

### Added
- Created the v2 fork under `nano-banana-mcpv2`.
- Added dynamic model resolution to `generate_image`, `edit_image`, and `continue_editing` tools.
- Supported specifying model name via a new optional `model` tool parameter.
- Supported server-wide default model configuration using the `GEMINI_IMAGE_MODEL` environment variable.
- Configured default model fallback to the newer standard `gemini-3.1-flash-image` (replacing legacy `gemini-2.5-flash-image-preview`).
- Added a `prepare` script to `package.json` to support direct installation from GitHub via git URL.
- Implemented automated release workflow via GitHub Actions (`.github/workflows/release.yml`) for main releases and beta pre-releases.
