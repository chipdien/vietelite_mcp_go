# Changelog

All notable changes to the VietElite Go MCP Server are documented here.

Release notes for a GitHub Release are taken from the section whose heading
matches the pushed tag. Keep headings in the form `## vX.Y.Z` (optionally
`## [vX.Y.Z]`) so `.github/workflows/release.yml` can extract them.

## v1.3.0

- Sync MCP tools and resources with the latest 2026-12 database schema across `identity_service`, `class_service`, `finance_service`, and `crm_service`.
- Add `reference://crm-tags` resource and update `server://capabilities` metadata.
- Add finance refund tools (`list_refunds`, `get_refund_detail`) and include refund & wallet transaction details in `get_invoice_detail`, `get_student_payment_history`, and `reconcile_invoice_vs_receipts`.
- Include waiting list (`edu_class_waiting_list`) and CRM approval outbox (`edu_crm_approval_outbox`) status in `get_student_enrollment_history`.
- Add CRM tools (`get_opportunity_detail`, `list_crm_tasks`, `list_call_handovers`) and support ticket tool (`list_support_tickets`).

## v1.2.8

- Fix `header mismatch: Mcp-Method: missing required header` on SSE `initialize` by stripping `Mcp-Protocol-Version` when `Mcp-Method` is absent on `SSEServer` requests.

## v1.2.7

- Add one-click **"Cập nhật ngay"** directly inside the Dashboard (`POST /api/dashboard/apply-update`) to download, checksum-verify, install the new binary, and in-place restart via `syscall.Exec` preserving PID.

## v1.2.6

- Fix `.github/workflows/release.yml` to publish raw binary asset (`vietelite-mcp_<tag>_linux_amd64`) and `checksums.txt` alongside `.tar.gz` so `--update` and Dashboard update check work out of the box.

## v1.2.5

- Show exact HTTP status and error/non-JSON response details in the dashboard update checker (`dashboard/static/dashboard.html`) and log update check errors (`[DASHBOARD_UPDATE]`) in `dashboard/dashboard.go`.
- Allow both `GET` and `POST` on `/api/dashboard/check-update`.

## v1.2.4

- Disable `mcp-go` loopback-only Host header rejection (`WithSSEDisableLocalhostProtection(true)`) so SSE works behind reverse proxies (`cloudflared`, Nginx) forwarding to `127.0.0.1` with a public `Host` header.

## v1.2.3

- Add web dashboard at `/` with `.env` login (`MCP_AUTH_USERNAME`, `MCP_AUTH_PASSWORD`), live MySQL pool health/latency, recent logs viewer (`logs/mcp.log`), capability gaps viewer (`data/gaps.db`), and GitHub update check.
- Add SQLite-backed MCP API key management (`data/apikeys.db`) with SHA-256 key hashing, one-time raw key display, last-used tracking, and key revocation.
- Update MCP HTTP auth middleware to accept both static `MCP_AUTH_TOKEN` and active dashboard-issued API keys (`Authorization: Bearer` or `X-API-Key`).

## v1.2.2

- Target release builds exclusively to `linux/amd64` (Ubuntu 22.04.5 LTS x86_64) in `.github/workflows/release.yml`.
- Update default self-update repository (`updater.DefaultRepo`) and documentation to `chipdien/vietelite_mcp_go`.

## v1.2.0

- Add 15+ domain and operational MCP tools across Academic, Finance, Payroll, Reconciliation, and Analytics:
  - Academic: `get_class_detail`, `get_session_detail`, `list_students_at_risk`, `list_ungraded_homework`, `get_homework_submissions`.
  - Finance: `get_invoice_detail`, `list_unpaid_invoices`, `find_unallocated_receipts`.
  - Payroll & Reconciliation: `get_my_payroll`, `get_teacher_payroll_detail`, `get_my_contract`, `reconcile_payroll_vs_contract`, `reconcile_invoice_vs_receipts`, `reconcile_bank_vs_receipts`.
  - Aggregates: `get_center_dashboard`, `compare_centers_performance`, `get_network_overview`.
  - Core Business: `get_student_payment_history`, `get_student_enrollment_history`, `get_class_debt_summary`.
- Add MCP Resources: database schema docs (`schema://*`), capability gaps report (`gaps://report`), and role guides (`guide://tools-by-role/*`).
- Add SQLite capability gap store (`data/gaps.db`) with automatic query logging from `execute_read_query` and explicit gap reporting tools (`log_capability_gap`, `summarize_capability_gaps`).
- Set active school year 2026-2027 (`school_year_id = 2026`) as default across Go and TypeScript tools (`search_classes`, `get_student_detail`, `get_daily_class_schedule`, `get_student_enrollment_history`, `get_absent_alerts`, `computeCenterMetrics`, `get_network_overview`).
- Fix `get_absent_alerts` attendance status matching (`absence`, `n_absence`), add center filter, and enrich with student/parent contact profiles.

## v1.1.0

- Add automated release builds: pushing a `v*` tag cross-compiles binaries for
  linux/macOS/Windows on amd64 and arm64, publishes `checksums.txt`, and creates
  a GitHub Release.
- Add `--version` to print version, commit, build date, and platform.
- Add self-update support via GitHub Releases:
  - `--check-update` reports whether a newer release exists (exit code `2` when
    one is available).
  - `--update` downloads, checksum-verifies, and atomically installs the newest
    release.
  - `MCP_AUTO_UPDATE=1` performs the same update check on startup.
- Update notices are written to stderr and the log file, never to stdout, so the
  stdio transport's JSON-RPC stream is never corrupted.

## v1.0.0

- Initial documented release of the Go MCP server with generic and business
  tools, stdio and SSE transports, and bearer-token auth for SSE.
