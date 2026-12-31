> **迁移说明 / Migration notice**
>
> 本项目已迁移到 [Luck9Star/mhtml](https://github.com/Luck9Star/mhtml)，本仓库不再维护。下载地址：[v0.8.0-l9s.1](https://github.com/Luck9Star/mhtml/releases/tag/v0.8.0-l9s.1)。
>
> - 启动命令从 `mhtml-server …` 改为 `mhtml serve …`。命令行参数和环境变量不变（新版仍接受 `--cache-dir` / `MHTML_CACHE_DIR`，但会忽略它）。
> - HTTP API 兼容，Dify 等调用方不用改配置。兼容性测试的 85 个用例中没有不兼容的情况，只有版本查询接口和错误详情的文字有差异。
> - 注意：新程序的文件名也是 `mhtml`。如果在同一台机器上同时安装 [上游 doggy8088/mhtml](https://github.com/doggy8088/mhtml)，两者会冲突。
> - 旧版本仍可下载：包括 [v0.1.0](https://github.com/Luck9Star/mhtml-server/releases/tag/v0.1.0) 和 [v0.1.2](https://github.com/Luck9Star/mhtml-server/releases/tag/v0.1.2) 发布包，以及对应的 [Go 模块标签](https://github.com/Luck9Star/mhtml-server/tags)。
>
> This project has moved to [Luck9Star/mhtml](https://github.com/Luck9Star/mhtml), and this repository is no longer maintained. Download: [v0.8.0-l9s.1](https://github.com/Luck9Star/mhtml/releases/tag/v0.8.0-l9s.1).
>
> - The start command changes from `mhtml-server …` to `mhtml serve …`. Flags and environment variables remain the same (the new version still accepts `--cache-dir` / `MHTML_CACHE_DIR`, but ignores it).
> - The HTTP API is compatible, so callers such as Dify do not need to change their configuration. A compatibility test found no incompatible cases out of 85; the only differences were in the version endpoint and the wording of error details.
> - Warning: the new binary is also named `mhtml`, which conflicts with [upstream doggy8088/mhtml](https://github.com/doggy8088/mhtml) if both are installed on the same machine.
> - Old versions remain available: the [v0.1.0](https://github.com/Luck9Star/mhtml-server/releases/tag/v0.1.0) and [v0.1.2](https://github.com/Luck9Star/mhtml-server/releases/tag/v0.1.2) releases, and the corresponding [Go module tags](https://github.com/Luck9Star/mhtml-server/tags).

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
