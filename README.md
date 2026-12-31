# mhtml-server

HTTP server wrapper for [mhtml](https://github.com/doggy8088/mhtml) — converts Markdown into self-contained, offline-ready HTML pages.

## Features

- **Pinned & embedded `mhtml` v0.8.0**: Downloaded and SHA-256 verified at build time via `scripts/fetch-mhtml.sh`, embedded per-platform with `go:embed`, extracted to a private `0700`/`0500` cache directory at startup, and verified by SHA-256 + `--version` before serving.
- **Safe by default**: Always passes `--no-config --no-unsafe-html` to `mhtml`. Listens on `127.0.0.1:8080` by default. Optional Bearer token authentication on `/v1/*`.
- **Three input modes on `POST /v1/render`**:
  - `application/json` (`markdown` + `options`)
  - `multipart/form-data` (`file` upload + `options` JSON or individual fields + optional `theme_css`)
  - `text/markdown` / `text/plain` (raw UTF-8 body + query parameters)
- **Themes & filtered inline CSS**:
  - Built-in `enterprise` theme (clean light/dark, table column-width aware) + `mhtml`'s built-in themes (`auto`, `light`, `dark`, `airmail`, `majolica`, `night-market`).
  - Optional server-registered external themes directory (`--themes-dir` / `MHTML_THEMES_DIR`), strictly validated by name regex (`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`) and **CSS-only policy** (directories containing `.html`, `.js`, subdirectories, or symlinks are rejected so theme templates cannot inject scripts).
  - Optional inline `theme_css` (up to 256 KiB), filtered to reject `<`, `@import`, `expression()`, backslash-escaped `url()`, and any `url()` outside `data:image/`.
- **RFC 9457 errors**: All error responses use `application/problem+json` with `X-Request-Id`.

## Quick Start

```bash
# 1. Fetch and verify the pinned mhtml binary for your host platform
./scripts/fetch-mhtml.sh

# 2. Build and run (listens on 127.0.0.1:8080 by default)
make build
./bin/mhtml-server
```

### Example Requests

```bash
# JSON -> HTML
curl -sS -X POST http://127.0.0.1:8080/v1/render \
  -H 'Content-Type: application/json' \
  -d '{"markdown":"# Hello\n\nWorld","options":{"theme":"enterprise","toc":true,"toc_title":"目录"}}' \
  -o out.html

# Multipart file upload
curl -sS -X POST http://127.0.0.1:8080/v1/render \
  -F 'file=@doc.md' -F 'theme=enterprise' -o out.html

# Raw text/markdown
curl -sS -X POST 'http://127.0.0.1:8080/v1/render?theme=enterprise&lang=zh-CN' \
  -H 'Content-Type: text/markdown; charset=utf-8' \
  --data-binary @doc.md -o out.html
```

## Configuration Flags & Environment Variables

| Flag | Env Var | Default | Description |
| --- | --- | --- | --- |
| `--listen` | `MHTML_LISTEN` | `127.0.0.1:8080` | Listen address |
| `--auth-token` | `MHTML_AUTH_TOKEN` | *(empty)* | Optional Bearer token for `/v1/*` |
| `--themes-dir` | `MHTML_THEMES_DIR` | *(empty)* | Directory of registered CSS-only external themes |
| `--cache-dir` | `MHTML_CACHE_DIR` | OS cache dir | Private directory for extracted `mhtml` binary and built-in theme |
| `--default-lang` | `MHTML_DEFAULT_LANG` | `auto` | Language when the request omits `lang` |
| `--max-concurrent` | `MHTML_MAX_CONCURRENT` | `NumCPU` | Max concurrent `mhtml` processes |
| `--render-timeout` | `MHTML_RENDER_TIMEOUT` | `15s` | Per-request render timeout |
| `--queue-timeout` | `MHTML_QUEUE_TIMEOUT` | `5s` | Max wait for a concurrency slot |
| `--max-markdown-bytes` | `MHTML_MAX_MARKDOWN_BYTES` | `2097152` (2 MiB) | Max Markdown input size |
| `--rate-limit` | `MHTML_RATE_LIMIT` | `0` (off) | Optional per-IP req/s limit on `/v1/render` |
| `--rate-limit-burst` | `MHTML_RATE_LIMIT_BURST` | `10` | Burst size for per-IP rate limiter |

## Page language

The default is `auto`, preserving mhtml's behavior: when a request omits `lang`, mhtml detects Simplified Chinese (`zh-Hans`), Traditional Chinese (`zh-Hant`), Japanese, or Korean when it has a clear signal, and otherwise uses `en`. Detection is disabled by `enhance=false`, in which case an omitted language becomes `en`.

Set `--default-lang zh-CN` or `MHTML_DEFAULT_LANG=zh-CN` to use a fixed language for every request that omits `lang`. A language supplied by the request always takes priority. Command-line flags override the corresponding environment variables. The server refuses to start if the default language is invalid.

Pages whose effective language is `zh`, `zh-CN`, `zh-SG`, or `zh-Hans` (including `zh-Hans-CN`; case-insensitive) receive Simplified Chinese text for the interactive table and code controls, the note alert title (`備註` becomes `备注`), the reading time line (`約 N 分鐘閱讀` becomes `约 N 分钟阅读`), and the default side outline title (`目錄` becomes `目录`). A `toc_title` supplied by the request is kept exactly as written. The default table of contents title `Contents` is not changed. Other languages, including `zh-TW`, `zh-HK`, `zh-Hant`, `ja`, and `ko`, keep mhtml's original text. This applies to both HTML and JSON responses. If the expected UI text is not found, the server logs a warning with the request ID and returns the original page.

## Documentation & Licenses

- Architecture & design plan: [docs/PLAN.md](docs/PLAN.md)
- HTTP API specification (OpenAPI 3.1): [docs/openapi.yaml](docs/openapi.yaml)
- Third-party licenses (`mhtml` MIT, `Ondine` / `Pele` MIT): [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES)
- Project license: [LICENSE](LICENSE) (MIT)
