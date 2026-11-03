# Changelog

## 1.1.1

- Fix real browser login and write-review forms: preserve same-origin POST origins while suppressing cross-origin referrers. Opaque and hostile origins remain blocked.
- Verify the original failure and corrected browser form submission with isolated test credentials; extend HTTP and Workers regression checks.
- Document `npm.cmd` for PowerShell installations that block `npm.ps1`.

## 1.1.0

- Optional hosted MCP on Cloudflare Workers with SQLite Durable Objects, using the same 19 tools as local stdio.
- Durable OAuth codes/grants, browser review sessions, exact write approvals and upstream throttling survive restarts. Single-use approval consumption is committed before mutations.
- Optional separately authenticated Netlify API backend for deployments whose Cloudflare egress IP is blocked by AniList. Credentials remain in provider secret storage and the protected local vault.
- Guided deployment, token replacement, ChatGPT setup and read-only public-server smoke verification.
- Workers-compatible native fetch and strict redirect rejection; explicit errors for AniList IP blocks and temporary API shutdowns.
- Automated tests for the Workers runtime and private backend, plus live verification of all nine read tools through hosted OAuth. No live library mutations were used in validation.

## 1.0.0

- Standard personal stdio MCP with 19 anime/manga tools, direct-token setup, optional AniList authorization-code flow and authenticated local HTTP transport.
- Setup instructions for Codex, Claude Code, Pi, MCP Inspector and other compatible harnesses.
