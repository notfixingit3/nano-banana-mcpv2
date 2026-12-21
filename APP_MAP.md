# APP_MAP — nano-banana-mcpv2

Developer reference for the codebase. Single source of truth for architecture, entry points, and data flow.

---

## What it is

A [Model Context Protocol](https://modelcontextprotocol.io/) (MCP) server that exposes Google's Gemini and Imagen image generation APIs as MCP tools. Clients (Claude Desktop, Claude Code, Cursor, etc.) communicate over **stdin/stdout using JSON-RPC 2.0**.

- Language: **Go 1.27+**
- Binary: single statically-linked executable (~8.5 MB), zero runtime dependencies
- Transport: **stdio** (not HTTP)
- Protocol: **MCP 2024-11-05**

---

## File Layout

```
nano-banana-mcpv2/
├── main.go                        # Entire server — one file
├── main_test.go                   # Offline unit tests using net/http/httptest
├── go.mod                         # Module: github.com/notfixingit3/nano-banana-mcpv2
├── Dockerfile                     # Multi-stage Go 1.27 builder, Alpine 3.25 runtime (apk upgrade applied)
├── .github/
│   ├── FUNDING.yml                # Sponsorship links (GitHub Sponsors + Buy Me a Coffee)
│   └── workflows/
│       ├── ci.yml                 # PR and branch CI: module download, vet, test, build
│       └── release.yml            # Tag-triggered cross-compile + GitHub Release
├── assets/
│   ├── logo.png
│   └── sample_output.png
├── scripts/
│   └── test_generation.sh         # Manual smoke-test over stdio
├── APP_MAP.md                     # This file
├── CHANGELOG.md
├── README.md
├── TODO.md
└── TEST_REPORT.md
```

---

## Architecture

```
MCP Client (Claude, Cursor, etc.)
        │  stdin  (JSON-RPC requests, newline-delimited)
        ▼
  ┌─────────────────────────────────────────┐
  │              main()                     │
  │  bufio.Reader → processRequestLine()    │
  │             → handleRequest()           │
  │                                         │
  │  initialize     → sendResponse()        │
  │  tools/list     → getToolsList()        │
  │  tools/call     → handleToolCall()      │
  │         │                               │
  │         ├── configure_gemini_token      │
  │         ├── get_configuration_status    │
  │         ├── generate_image  ────────────┼──► Gemini :generateContent
  │         ├── generate_imagen ────────────┼──► Gemini :predict (Imagen)
  │         ├── edit_image      ────────────┼──► Gemini :generateContent
  │         ├── continue_editing            │    (uses lastImagePath global)
  │         ├── upscale_image   ────────────┼──► Gemini :generateContent (NB3 UPSCALE)
  │         └── get_last_image_info        │
  └─────────────────────────────────────────┘
        │  stdout (JSON-RPC responses, newline-delimited)
        ▼
  MCP Client
```

---

## Entry Points

| Invocation | Behaviour |
|---|---|
| `./nano-banana-mcpv2` | Start MCP server (reads stdin forever) |
| `./nano-banana-mcpv2 --setup` | Interactive CLI wizard: prompts for API key, validates it, saves globally |

---

## Key Functions in `main.go`

| Function | Purpose |
|---|---|
| `main()` | Parses `--setup` flag, initialises logger and context, runs stdin read loop |
| `processRequestLine(line)` | Trims, parses JSON-RPC envelope, calls `handleRequest` |
| `handleRequest(req)` | Routes on `req.Method`: `initialize`, `tools/list`, `tools/call` |
| `getToolsList()` | Returns the static `[]Tool` slice — **edit here to add/change tools** |
| `handleToolCall(id, name, args)` | Dispatches to per-tool handlers; loads API key first |
| `handleGenerateImage(...)` | Validates options, calls `generativelanguage.googleapis.com/:generateContent` |
| `handleGenerateImagen(...)` | Calls `generativelanguage.googleapis.com/:predict` (Imagen model) |
| `handleEditImage(...)` | Reads image(s) from disk, base64-encodes, calls `:generateContent` |
| `handleUpscaleImage(...)` | Reads 1–14 image(s), sends image-only `task: "UPSCALE"` request to NB3 `:generateContent` |
| `newGeminiRequest(...)` | Builds outbound Gemini HTTP requests with `x-goog-api-key` header auth (no `?key=` query param) |
| `redactSecrets(...)` | Redacts `key=` query params, `x-goog-api-key` headers, JSON `apiKey` fields, and configured API keys with `REDACTED` |
| `validateGeminiAPIKey(...)` | Validates an API key against `GET /v1beta/models` using `newGeminiRequest` |
| `buildGeminiImageRequest(...)` | Validates model capabilities and builds `GeminiRequest` payload |
| `buildUpscaleRequest(...)` | Validates NB3 model and `2K`/`4K`/`8K` size for `upscale_image` |
| `loadConfig()` | Returns `(apiKey, source)` — checks env → local file → global file |
| `saveConfig(key)` | Writes `~/.nano-banana-config.json` (0600) |
| `resolveModel(custom)` | Priority: tool arg → `GEMINI_IMAGE_MODEL` env → `gemini-nano-banana-3` |
| `getHTTPClient(imageSize)` | Returns 60s client normally, or 300s client for `4K`/`8K` requests |
| `extensionForMimeType(mime)` | Maps returned MIME type (`image/png`, `image/jpeg`, `image/webp`, `image/gif`) to file extension |
| `getImagesDirectory()` | Returns save path: `./generated_imgs/` or `~/nano-banana-images/` on system paths |
| `sendResponse(id, result)` | Marshals and writes a JSON-RPC success response to stdout |
| `sendError(id, code, msg, data)` | Marshals and writes a JSON-RPC error response to stdout |
| `sendToolError(id, msg, data)` | Sends a tool-level error as a successful RPC response with `isError: true` |
| `runSetupWizard()` | Interactive setup: reads key, validates against models endpoint, saves |

---

## Tool Inventory

All tools are defined in `getToolsList()` and dispatched in `handleToolCall()`.

### `configure_gemini_token`
Saves the API key to `~/.nano-banana-config.json`.
| Param | Type | Required |
|---|---|---|
| `apiKey` | string | ✅ |

### `generate_image`
Gemini native multimodal image generation (`gemini-nano-banana-3` default).
| Param | Type | Required |
|---|---|---|
| `prompt` | string | ✅ |
| `model` | string | — |
| `aspectRatio` | `1:1` `16:9` `9:16` `4:3` `3:4` `1:4` `4:1` `1:8` `8:1` | — |
| `imageSize` | `1K` `2K` `4K` `8K` (model-gated; `8K` NB3 only) | — |
| `thinkingLevel` | `minimal` `medium` `high` (NB3 only) | — |
| `background` | `auto` `opaque` `transparent` (NB3 only) | — |
| `grounding` | bool (NB3, NB2.1, NB2, Pro) | — |

### `generate_imagen`
Dedicated Imagen pipeline (`imagen-4.0-generate-001` default).
| Param | Type | Required |
|---|---|---|
| `prompt` | string | ✅ |
| `model` | `imagen-4.0-generate-001` `…-ultra-…` `…-fast-…` | — |
| `aspectRatio` | `1:1` `3:4` `4:3` `9:16` `16:9` | — |
| `numberOfImages` | int 1–4 | — |
| `negativePrompt` | string | — |

### `edit_image`
Reads an image from disk, sends it with the prompt to Gemini for editing (`gemini-nano-banana-3` default).
| Param | Type | Required |
|---|---|---|
| `imagePath` | string (full path) | ✅ |
| `prompt` | string | ✅ |
| `referenceImages` | `[]string` (file paths; up to 14 on NB3) | — |
| `model` | string | — |
| `aspectRatio` | `1:1` `16:9` `9:16` `4:3` `3:4` `1:4` `4:1` `1:8` `8:1` | — |
| `imageSize` | `1K` `2K` `4K` `8K` (model-gated) | — |
| `thinkingLevel` | `minimal` `medium` `high` (NB3 only) | — |
| `background` | `auto` `opaque` `transparent` (NB3 only) | — |
| `grounding` | bool (NB3, NB2.1, NB2, Pro) | — |

### `continue_editing`
Same as `edit_image` but automatically uses `lastImagePath` (session global).
| Param | Type | Required |
|---|---|---|
| `prompt` | string | ✅ |
| `referenceImages` | `[]string` | — |
| `model` | string | — |
| `aspectRatio` | `1:1` `16:9` `9:16` `4:3` `3:4` `1:4` `4:1` `1:8` `8:1` | — |
| `imageSize` | `1K` `2K` `4K` `8K` (model-gated) | — |
| `thinkingLevel` | `minimal` `medium` `high` (NB3 only) | — |
| `background` | `auto` `opaque` `transparent` (NB3 only) | — |
| `grounding` | bool (NB3, NB2.1, NB2, Pro) | — |

### `upscale_image`
Direct image-only upscaling (`gemini-nano-banana-3` only, `imageConfig.task = "UPSCALE"`).
| Param | Type | Required |
|---|---|---|
| `imagePath` | string (single file path) | —* |
| `imagePaths` | `[]string` (1–14 file paths) | —* |
| `imageSize` | `2K` (default) `4K` `8K` | — |
| `model` | `gemini-nano-banana-3` | — |

\* At least one of `imagePath` or `imagePaths` must be provided (1–14 total images).

### `get_configuration_status`
Returns whether an API key is configured, where it came from, and the active default Gemini image model.
No parameters.

### `get_last_image_info`
Returns path, size, and modified time of the last saved image in this session.
No parameters.

---

## Configuration Priority

```
1. Tool argument (model param)         ← highest
2. GEMINI_API_KEY / GEMINI_IMAGE_MODEL env vars
3. ~/.nano-banana-config.json          (written by configure_gemini_token / --setup)
4. ./nano-banana-config.json           (v1 migration — auto-promoted to global on first load)
```

Config file schema:
```json
{ "geminiApiKey": "your-key-here" }
```

---

## API Endpoints Used

| Tool | Endpoint |
|---|---|
| `generate_image`, `edit_image`, `continue_editing`, `upscale_image` | `POST https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent` |
| `generate_imagen` | `POST https://generativelanguage.googleapis.com/v1beta/models/{model}:predict` |
| `--setup` validation | `GET https://generativelanguage.googleapis.com/v1beta/models` |

Auth: API key in the `x-goog-api-key` HTTP header (via `newGeminiRequest`), never in the URL query string. OAuth is not supported.

---

## Image Output

Saved automatically after every successful generation or edit.

| Platform | Path |
|---|---|
| Windows | `%USERPROFILE%\Documents\nano-banana-images\` |
| macOS/Linux (normal cwd) | `{cwd}/generated_imgs/` |
| macOS/Linux (system path) | `~/nano-banana-images/` |

Filename pattern (extension matches returned MIME type for Gemini tools, defaulting to `.png`):
- `generated-YYYYMMDD-HHMMSS-NNNNNN.<ext>` — from `generate_image`
- `imagen-YYYYMMDD-HHMMSS-NNNNNN.png` — from `generate_imagen`
- `edited-YYYYMMDD-HHMMSS-NNNNNN.<ext>` — from `edit_image` / `continue_editing`
- `upscaled-YYYYMMDD-HHMMSS-NNNNNN.<ext>` — from `upscale_image`

The path of the most recently saved image is stored in the `lastImagePath` global and used by `continue_editing`.

---

## Environment Variables

| Variable | Effect |
|---|---|
| `GEMINI_API_KEY` | API key (overrides config file) |
| `GEMINI_IMAGE_MODEL` | Default model for `generate_image` / `edit_image` / `continue_editing` |
| `NANO_BANANA_LOG_FILE` | Path to diagnostic log file (safe — does not touch stdio) |

---

## Build, CI & Release

CI (`.github/workflows/ci.yml`) runs on every pull request and on pushes to `main` and `dev`. It pins Go from `go.mod` (1.27). The same commands locally:

```bash
go mod download
go vet ./...
go test ./...
go build -o nano-banana-mcpv2 main.go
```

`main_test.go` uses `net/http/httptest` against a stubbed `geminiAPIBaseURL` so CI runs offline with no API keys. `scripts/test_generation.sh` calls the live Gemini API and needs `GEMINI_API_KEY`; run it by hand when you want a live smoke test.

Optional local security scan (not part of CI):

```bash
gosec ./...
```

Release is fully automated and separate from CI: push a `v*` tag on `dev`, and `.github/workflows/release.yml` uses `actions/setup-go` v7 with the Go version from `go.mod`, cross-compiles 5 binaries, and creates a GitHub Release. Tags containing `-` (e.g. `v0.2.0-beta.1`) are marked pre-release automatically. That workflow does not run on pull requests.

Release targets: `linux/amd64`, `linux/arm64`, `darwin/arm64`, `darwin/amd64`, `windows/amd64`.

---

## Logging

All diagnostic output goes to the log file (`NANO_BANANA_LOG_FILE`), never to stderr or stdout, to keep the stdio MCP stream clean. If no log file is set, the server runs silently.

`logMessage`, MCP error outputs (`sendToolError`, `sendError`), stderr diagnostics, and `--setup` CLI messages pass through `redactSecrets`, which replaces any `key=` query parameters, `x-goog-api-key` header values, JSON `apiKey`/`geminiApiKey` fields, and literal occurrences of configured API keys with `REDACTED`.

Fatal errors (stdin read failure) write to stderr and exit 1.

---

## Global State

| Variable | Type | Purpose |
|---|---|---|
| `lastImagePath` | `string` | Path of the most recently saved image; used by `continue_editing` |
| `httpClient` | `*http.Client` | Shared HTTP client, 60s timeout (300s copy used for `4K`/`8K` requests) |
| `geminiAPIBaseURL` | `string` | Base URL for Gemini REST API (`https://generativelanguage.googleapis.com`; overridable in tests) |
| `outputWriter` | `io.Writer` | JSON-RPC response writer (`os.Stdout`; overridable in tests) |
| `logFile` | `*os.File` | Log file handle (nil if logging disabled) |
| `globalCtx` | `context.Context` | Cancelled on SIGINT/SIGTERM; passed to all outbound HTTP requests |
