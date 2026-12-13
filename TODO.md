# TODO

## Revisit later — Dec 12, 2026

No dependency updates were held back.

- Run `docker build -t nano-banana-mcpv2 .` when a Docker daemon is available to verify the Go 1.25 builder and Alpine 3.25 runtime images end to end.
- Format `main.go` with `gofmt` in a separate change. It was already listed by `gofmt -l .` before these dependency updates and is intentionally unchanged here.
