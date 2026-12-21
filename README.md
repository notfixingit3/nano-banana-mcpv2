<p align="center">
  <img src="assets/logo.png" alt="Nano Banana MCP v2 Logo" width="300" />
</p>

<p align="center">
  <sub><i>Logo generated using nano-banana-mcp 🍌</i></sub>
</p>

<p align="center">
  <a href="https://github.com/notfixingit3/nano-banana-mcpv2/actions/workflows/ci.yml"><img src="https://github.com/notfixingit3/nano-banana-mcpv2/actions/workflows/ci.yml/badge.svg" alt="CI Status" /></a>
  <a href="https://github.com/notfixingit3/nano-banana-mcpv2/actions/workflows/release.yml"><img src="https://github.com/notfixingit3/nano-banana-mcpv2/actions/workflows/release.yml/badge.svg" alt="Release Workflow Status" /></a>
  <a href="https://github.com/notfixingit3/nano-banana-mcpv2/releases"><img src="https://img.shields.io/github/v/release/notfixingit3/nano-banana-mcpv2?include_prereleases" alt="Latest Release" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/notfixingit3/nano-banana-mcpv2" alt="License" /></a>
  <a href="https://goreportcard.com/report/github.com/notfixingit3/nano-banana-mcpv2"><img src="https://goreportcard.com/badge/github.com/notfixingit3/nano-banana-mcpv2" alt="Go Report Card" /></a>
  <a href="https://github.com/sponsors/notfixingit3"><img src="https://img.shields.io/github/sponsors/notfixingit3?label=Sponsor&logo=github&color=pink" alt="GitHub Sponsors" /></a>
  <img src="https://img.shields.io/badge/Go-1.22+-00ADD8?logo=go&logoColor=white" alt="Go 1.22+" />
</p>

# Nano-Banana MCP Server v2 🍌

An enhanced Model Context Protocol (MCP) server that provides AI image generation, editing, and upscaling capabilities using Google's Gemini Multimodal Image APIs (`gemini-nano-banana-3` default, plus `gemini-nano-banana-2.1`, `gemini-3.1-flash-image`, `gemini-3.1-flash-lite-image`, `gemini-3-pro-image`, and Imagen 4).

This is a **v2 fork** of the original `nano-banana-mcp` server, updated to support modern Gemini models, custom model configuration, and direct-from-GitHub installation.

---

### 🎨 Sample Output (Imagen 4)

Here is a preview image generated using the `generate_imagen` tool with the default `imagen-4.0-generate-001` model:

<p align="center">
  <img src="assets/sample_output.png" alt="Sample Imagen 4 Output" width="400" />
</p>

For full visual verification and diagnostic logs for this version tag, see the [TEST_REPORT.md](TEST_REPORT.md).

---

## ✨ Features

- 🎨 **Generate Images**: Create new images from text descriptions up to 8K resolution with optional Google Search grounding, thinking levels, and native alpha transparency (`gemini-nano-banana-3`).
- ✏️ **Edit Images**: Modify existing images using text prompts and up to 14 reference images.
- 🔄 **Iterative Editing**: Refine the last generated or edited image sequentially.
- 🔍 **Direct Upscaling**: Upscale 1 to 14 existing images to 2K, 4K, or 8K using `upscale_image` (`gemini-nano-banana-3`).
- 🧠 **Dynamic Model Selection**: Specify which model to use via tool parameters, environment variables, or rely on the `gemini-nano-banana-3` default.
- 🚀 **Zero-Publish Install**: Install directly from your GitHub repository using standard Git URLs.
- 📁 **Cross-Platform Auto-Saving**: Automatically saves generated images locally under platform-appropriate directories with file extensions matching the returned MIME type.

---

## 🛠️ Supported Gemini Models

By default, the server uses **`gemini-nano-banana-3`** (Nano Banana 3). Every older stable Nano Banana model remains selectable via the `model` tool parameter or the `GEMINI_IMAGE_MODEL` environment variable.

| Model ID | Name / Tier | Output Sizes | New Aspect Ratios (`1:4`, `4:1`, `1:8`, `8:1`) | Grounding | NB3-Only Features (`background`, `thinkingLevel`, `upscale_image`) | Notes |
|---|---|---|---|---|---|---|
| **`gemini-nano-banana-3`** | Nano Banana 3 **(Default)** | `1K`, `2K`, `4K`, `8K` | Yes | Yes | Yes | Up to 14 reference images; 8K uses a 300s HTTP timeout |
| **`gemini-nano-banana-2.1`** | Nano Banana 2.1 | `1K`, `2K`, `4K` | Yes | Yes | No | Fast Flash-tier generation and editing |
| **`gemini-3.1-flash-image`** | Nano Banana 2 | `1K`, `2K`, `4K` | Yes | Yes | No | Previous default; set `GEMINI_IMAGE_MODEL=gemini-3.1-flash-image` to keep it |
| **`gemini-3.1-flash-lite-image`** | Nano Banana 2 Lite | `1K` (fixed) | Yes | No | No | Lowest-cost/fastest tier; recommended replacement for `gemini-2.5-flash-image` |
| **`gemini-3-pro-image`** | Nano Banana Pro | `1K`, `2K`, `4K` | No | Yes | No | High-fidelity reasoning model |
| **`gemini-2.5-flash-image`** | Legacy | Default only | No | No | No | Shutdown announced **March 15, 2027**; migrate to `gemini-3.1-flash-lite-image` |

> **Deprecation note:** Preview IDs `gemini-3.1-flash-image-preview` and `gemini-3-pro-image-preview` had a shutdown date of June 25, 2026 and should not be used.

Official documentation:
- [Gemini Nano Banana 3 (AI Studio)](https://aistudio.google.com/docs/models/gemini-nano-banana-3)
- [Gemini Nano Banana 3 Guide (Google Cloud)](https://docs.cloud.google.com/gemini/platform/models/guides/gemini-nano-banana-3)
- [Gemini Image Generation](https://aistudio.google.com/docs/image-generation)
- [Gemini API Deprecations](https://aistudio.google.com/docs/deprecations)

---

## 🔑 Configuration & Environment Variables

The server checks configuration in the following priority:

1.  **Tool Arguments**: Pass `model` explicitly inside tool calls (highest priority).
2.  **Environment Variables**:
    *   `GEMINI_API_KEY`: Your Gemini developer token from [Google AI Studio](https://aistudio.google.com/app/apikey).
    *   `GEMINI_IMAGE_MODEL`: Set a default model server-wide (e.g., `gemini-3.1-flash-image` to keep the pre-0.2.0 default, or `gemini-3-pro-image`).
The API key is sent to Google in the `x-goog-api-key` HTTP header, never in the request URL, and API keys are redacted (`REDACTED`) from the optional log file (`NANO_BANANA_LOG_FILE`) and from error output.

3.  **Global Configuration**: `~/.nano-banana-config.json` generated globally via the `configure_gemini_token` tool (with fallback/auto-migration for existing local files).

---

## 🔄 Upgrading & Key Migration from v1

If you are upgrading from the original `nano-banana-mcp` v1 server, your key migration is handled seamlessly:
*   **Automatic Detection**: The v2 server checks the current directory for any existing `.nano-banana-config.json` files from v1.
*   **Global Persistence**: If a local key is loaded and no global config exists, it automatically migrates the configuration globally to `~/.nano-banana-config.json`.
*   **Directory Independence**: After running the server once in your old workspace, you can safely delete the local `.nano-banana-config.json` file and use the tools from any workspace.

---

## 🔑 Getting Your API Key & Google AI Studio Limits

### How to Get Your API Key
1. Go to [Google AI Studio](https://aistudio.google.com/).
2. Click on **"Create API Key"** at the top left.
3. Select an existing Google Cloud project or create a new one, and copy your API key.

### Rate Limits & Pricing Plans
*   **Paid / Pay-As-You-Go Plan Required**: `gemini-nano-banana-3` (and Gemini 3 image models) require a **Paid / Pay-As-You-Go** billing tier in Google AI Studio — there is **no free tier** for Nano Banana 3 image generation.
*   **Nano Banana 3 Standard Pricing**:
    *   Output images: approx. **$0.0336** (`1K`), **$0.0504** (`2K`), **$0.113** (`4K`), **$0.3402** (`8K`) per image.
    *   Text/image input: **$1.50 per 1M tokens**.
    *   Google Search grounding: **5,000 free requests/month** shared across Gemini 3+ models, then **$14 per 1,000 requests**.
*   **Rate Limits**: Enforced at the project level. Exceeding your Requests Per Minute (RPM) or Tokens Per Minute (TPM) quotas will result in a `429: Resource Exhausted` error. You can monitor and adjust your limits in the Google AI Studio console settings.

---

## 🚀 Installation & Client Integration

### Method A: Build & Run Locally (Recommended for Development)
First, compile the Go binary inside the project directory:

```bash
go build -o nano-banana-mcpv2 main.go
```

To verify that your API key is configured correctly and image generation is functional over stdio, you can run the test script:

```bash
export GEMINI_API_KEY="your-api-key-here"
./scripts/test_generation.sh
```

Then add this to your MCP settings file (e.g., Cursor, Claude Desktop, or Claude Code config):

```json
{
  "mcpServers": {
    "nano-banana-mcpv2": {
      "command": "/path/to/nano-banana-mcpv2",
      "env": {
        "GEMINI_API_KEY": "your-gemini-api-key-here",
        "GEMINI_IMAGE_MODEL": "gemini-nano-banana-3"
      }
    }
  }
}
```

### Method B: Download Pre-compiled Binary
You can download the pre-compiled binary for your system (macOS ARM64/AMD64, Linux AMD64/ARM64, or Windows) directly from the [GitHub Releases](https://github.com/notfixingit3/nano-banana-mcpv2/releases) page.

Once downloaded, make it executable (`chmod +x nano-banana-mcpv2`) and add it to your path or reference it directly:

```json
{
  "mcpServers": {
    "nano-banana-mcpv2": {
      "command": "/path/to/downloaded/nano-banana-mcpv2",
      "env": {
        "GEMINI_API_KEY": "your-gemini-api-key-here"
      }
    }
  }
}
```

### Method C: Run via Docker
Build the minimal Docker image:

```bash
docker build -t nano-banana-mcpv2 .
```

Then configure your MCP client to run the server inside the Docker container:

```json
{
  "mcpServers": {
    "nano-banana-mcpv2": {
      "command": "docker",
      "args": [
        "run",
        "-i",
        "--rm",
        "-e",
        "GEMINI_API_KEY=your-gemini-api-key-here",
        "nano-banana-mcpv2"
      ]
    }
  }
}
```

---

## 🔧 Available Tools

### `generate_image`
Create a new image from a text description using Gemini multimodal native generation.
*   **`prompt`** (required): Description of the image to generate.
*   **`model`** (optional): Custom model name to use (defaults to `GEMINI_IMAGE_MODEL` or `gemini-nano-banana-3`).
*   **`aspectRatio`** (optional): Aspect ratio for the image (`1:1`, `16:9`, `9:16`, `4:3`, `3:4`, plus `1:4`, `4:1`, `1:8`, `8:1` on NB3 / NB2.1 / NB2 / NB2 Lite). Defaults to `1:1`.
*   **`imageSize`** (optional): Output resolution (`1K`, `2K`, `4K`, `8K`). `8K` is `gemini-nano-banana-3` only (uses a 300s HTTP timeout); `1K`–`4K` are supported on NB3, NB2.1, NB2, and Pro.
*   **`thinkingLevel`** (optional): Reasoning depth (`minimal`, `medium`, `high`). `gemini-nano-banana-3` only (model default is `medium`).
*   **`background`** (optional): Background mode (`auto`, `opaque`, `transparent`). `gemini-nano-banana-3` only; `transparent` outputs PNG with native alpha transparency.
*   **`grounding`** (optional): Boolean to enable Google Search grounding. Supported on NB3, NB2.1, NB2, and Pro.

### `generate_imagen`
Generate a new high-fidelity image from a text description using Google's dedicated Imagen model (e.g., `imagen-4.0-generate-001`).
*   **`prompt`** (required): Description of the image to generate.
*   **`model`** (optional): Dedicated Imagen model version (defaults to `imagen-4.0-generate-001`).
*   **`aspectRatio`** (optional): Aspect ratio for the image (`1:1`, `16:9`, `9:16`, `4:3`, `3:4`). Defaults to `1:1`.
*   **`numberOfImages`** (optional): Number of images to generate (1 to 4). Defaults to `1`.
*   **`negativePrompt`** (optional): Description of elements to avoid in the generated image.

### `edit_image`
Modify a specific existing image file.
*   **`imagePath`** (required): Full local file path of the base image.
*   **`prompt`** (required): Description of modifications.
*   **`referenceImages`** (optional): Array of image file paths for style transfer or guidance (up to 14 on `gemini-nano-banana-3`).
*   **`model`** (optional): Custom model name to use (defaults to `GEMINI_IMAGE_MODEL` or `gemini-nano-banana-3`).
*   **`aspectRatio`** (optional): Aspect ratio (`1:1`, `16:9`, `9:16`, `4:3`, `3:4`, plus `1:4`, `4:1`, `1:8`, `8:1` on supported models).
*   **`imageSize`** (optional): Output resolution (`1K`, `2K`, `4K`, `8K`, model-gated).
*   **`thinkingLevel`** (optional): Reasoning depth (`minimal`, `medium`, `high`, `gemini-nano-banana-3` only).
*   **`background`** (optional): Background mode (`auto`, `opaque`, `transparent`, `gemini-nano-banana-3` only).
*   **`grounding`** (optional): Boolean to enable Google Search grounding (supported models only).

### `continue_editing`
Refine the last image generated/edited in the active session.
*   **`prompt`** (required): Description of modification.
*   **`referenceImages`** (optional): Array of reference image file paths (up to 14 on `gemini-nano-banana-3`).
*   **`model`** (optional): Custom model name to use (defaults to `GEMINI_IMAGE_MODEL` or `gemini-nano-banana-3`).
*   **`aspectRatio`**, **`imageSize`**, **`thinkingLevel`**, **`background`**, **`grounding`** (optional): Same model-gated options as `edit_image`.

### `upscale_image`
Directly upscale 1 to 14 existing images using **`gemini-nano-banana-3`** (`imageConfig.task = "UPSCALE"`, image-only input) while preserving composition and aspect ratio.
*   **`imagePath`** (optional): Full local file path to a single image to upscale.
*   **`imagePaths`** (optional): Array of 1 to 14 local file paths to upscale. (Provide `imagePath`, `imagePaths`, or both, totaling 1–14 images.)
*   **`imageSize`** (optional): Target resolution (`2K`, `4K`, `8K`). Defaults to `2K`. `4K` and `8K` use an extended 300s HTTP timeout.
*   **`model`** (optional): Must be `gemini-nano-banana-3` (default).

### `get_last_image_info`
Check details of the last generated/edited/upscaled image in the active session (file path, file size, last modified timestamp).

### `get_configuration_status`
Verify if the Gemini token is configured, see its origin source, and check the active default Gemini image model.

### `configure_gemini_token`
Configure your Gemini API key:
*   **`apiKey`** (required): Your Google AI Studio Gemini API key.

---

## 📁 File Storage Directories
Images are saved automatically to:
- **Windows**: `%USERPROFILE%\Documents\nano-banana-images\`
- **macOS/Linux**: `./generated_imgs/` (or `~/nano-banana-images/` if run from system directories).

---

## ✅ CI

[CI](.github/workflows/ci.yml) runs on every pull request, whatever base branch it targets (`main`, `dev`, or another branch), and on pushes to `main` and `dev`. It uses the Go version in `go.mod` (1.22), downloads modules, then vets, runs unit tests (`main_test.go`, stubbed with `net/http/httptest` — no network calls or API keys), and builds.

Run the same checks locally:

```bash
go mod download
go vet ./...
go test ./...
go build -o nano-banana-mcpv2 main.go
```

`scripts/test_generation.sh` is a manual Gemini API smoke test. It needs `GEMINI_API_KEY` and stays outside CI.

A separate [Security workflow](.github/workflows/security.yml) runs pinned Trivy (filesystem and Docker image) and `govulncheck` CVE scans on pull requests and pushes to `main`, and weekly on Mondays.

Pushes of `v*` tags still use the separate [release workflow](.github/workflows/release.yml), which also reads the Go version from `go.mod` and cross-compiles release binaries. That workflow does not run on pull requests.

Maintenance follow-ups are tracked in [TODO.md](TODO.md).

---

## 🤝 Contributing & Branches

*   **`main`**: Production-ready, stable releases (tagged `v*.*.*`).
*   **`dev`**: Active features, improvements, and pre-releases (tagged `v*.*.*-beta.*`).

Make sure to commit changes to the `dev` branch and open a PR to `main` for release. CI must pass before merging.

---

## 📄 License & Credits

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

### Acknowledgments
*   **Original Project**: Forked from the excellent [ConechoAI/Nano-Banana-MCP](https://github.com/ConechoAI/Nano-Banana-MCP) (originally generated by Claude Code).
*   **Google AI**: For the powerful Gemini Multimodal Image APIs.
*   **Anthropic**: For the Model Context Protocol (MCP) specification.