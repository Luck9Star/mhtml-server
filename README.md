# mhtml-server

HTTP server wrapper for [mhtml](https://github.com/doggy8088/mhtml) — converts Markdown into self-contained, offline-ready HTML pages.

## Highlights

- Wraps pinned `mhtml` v0.8.0 (embedded at build time, verified by SHA-256 at build and startup).
- Always invokes `mhtml` with `--no-config --no-unsafe-html`.
- Supports `application/json`, `multipart/form-data` file upload, and raw `text/markdown` requests.
- Includes the built-in `enterprise` theme alongside `mhtml`'s built-in themes, plus optional server-registered CSS-only external themes and filtered inline CSS.
- Listens on `127.0.0.1:8080` by default with optional Bearer token authentication.

## Documentation

- Architecture & design plan: [docs/PLAN.md](docs/PLAN.md)
- HTTP API specification (OpenAPI 3.1): [docs/openapi.yaml](docs/openapi.yaml)
- Third-party licenses: [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES)

## License

MIT — see [LICENSE](LICENSE).
