# TODO

## Revisit later — Dec 12, 2026

No dependency updates were held back.

- ~~Run `docker build -t nano-banana-mcpv2 .` when a Docker daemon is available to verify the Go 1.25 builder and Alpine 3.25 runtime images end to end.~~ Done (Dec 21, 2026): verified the Go 1.27 builder and Alpine 3.25 runtime (with `apk upgrade` applied) end to end; pinned Trivy v0.77.0 reports zero HIGH/CRITICAL findings on the image.
- Format `main.go` with `gofmt` in a separate change. It was already listed by `gofmt -l .` before these dependency updates and is intentionally unchanged here.
- Verify explicit output MIME type request fields (e.g., `generationConfig.imageConfig.outputMimeType` vs `imageOutputOptions`) against the live Gemini Developer API `v1beta` `generateContent` schema before adding them; omitted for now rather than guessing (transparent PNG output currently relies on `background: "transparent"` defaulting to `image/png` on `v1beta` and saves with a `.png` extension matching the returned MIME type).
- Live header-auth check (Dec 13, 2026): one live `generate_image` call to `gemini-nano-banana-3` with the `x-goog-api-key` header got HTTP 429 (free-tier quota, limit 0), not an auth error, and the key did not appear in the log, stdout, or stderr. A successful image generation on a paid-tier key is still to be confirmed.
- Consider adding a `CheckRedirect` policy on `httpClient` that strips `x-goog-api-key` if an outbound request is ever redirected to a different host, and consider non-echoing terminal input when prompting for the API key in `--setup`.

## Future Nano Banana 3 Work

- Mask editing support for `gemini-nano-banana-3`.
- Layer decomposition support for `gemini-nano-banana-3`.
- SVG layering (`imageConfig.task = "SVG_LAYERING"`) with `image/svg+xml` handling.
- Dense perception support for `gemini-nano-banana-3`.
- Optional `streamGenerateContent` streaming for slow 8K generations alongside the current 300-second HTTP timeout.
