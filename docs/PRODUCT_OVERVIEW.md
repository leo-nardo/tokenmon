# tokenmon – Product Overview

## Purpose
Monitor and record token usage of LLM‑powered CLI tools, storing per‑session data (prompts, context size, token counts, cost, tool calls) locally in SQLite (`~/.tokenmon/tokenmon.db`).

## Core Architecture
- **CLI (`cmd/tokenmon/main.go`)** – parses sub‑commands (`run`, `show`), starts the proxy, creates a session, runs the child command, and prints a summary.
- **Proxy (`internal/proxy`)** – lightweight HTTP/HTTPS proxy that intercepts `CONNECT` to `api.anthropic.com`, performs MITM TLS using a locally generated CA, and forwards other traffic transparently.
- **Certificate Authority (`internal/cert`)** – generates a persistent CA (`ca-key.pem`, `ca-cert.pem`) in `~/.tokenmon/` on first run and issues per‑host certificates on‑the‑fly.
- **Storage (`internal/storage`)** – SQLite database with `sessions` and `steps` tables; provides helpers to create/end sessions and query data.
- **Intercept (`internal/intercept`)** – parses request bodies and SSE streams, extracts model, user prompt, tool calls, token usage, and stores them as `steps`.
- **Runner (`internal/runner`)** – executes the target CLI with environment variables (`HTTPS_PROXY`, `SSL_CERT_FILE`, etc.) pointing to the proxy and CA.
- **Display (`internal/display`)** – formats session lists and detailed step tables for the `tokenmon show` commands.

## Key Features
- Automatic CA generation and TLS MITM for secure interception.
- Detailed per‑step metrics (model, tokens, cost, tools used).
- Local SQLite storage – no external services, easy to audit.
- Simple CLI interface (`tokenmon <cmd>`, `tokenmon show`).

## Roadmap (high‑level)
1. **Sprint 1** – Basic infrastructure (CA, proxy, DB, CLI integration). ✅
2. **Sprint 2** – Full MITM handling, step recording, basic summary.
3. **Sprint 3** – Export to JSON/CSV, richer UI with `lipgloss`.
4. **Sprint 4** – Windows support, read‑only mode, CI/CD pipeline.

## Recommendations
- Add unit tests for CA generation, proxy start/stop, and DB schema.
- Provide a `README.md` with quick‑start instructions.
- Consider exporting session data for integration with budgeting dashboards.
- Harden TLS handling (certificate revocation, rotation).

*Document created for internal review and placed in `docs/PRODUCT_OVERVIEW.md`.*
