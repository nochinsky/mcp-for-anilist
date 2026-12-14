# Changelog

## 2.0.0 — unreleased

Rewritten in Go as one small program for AI harnesses on your computer.

- **A single static binary**, standard library only: no Node.js, npm or dependencies. Releases
  have builds for Linux, macOS and Windows; `go install` works too.
- **Six tools instead of nineteen:** `anilist_profile`, `anilist_library`, `anilist_search`,
  `anilist_details`, `anilist_save` (adds or changes an entry: status, progress, volumes, score,
  rewatches, notes, privacy, dates) and `anilist_remove`. Answers are compact text lines instead
  of JSON: a list entry takes about a tenth of the space.
- The library reads 100 entries per request (AniList's list collection) instead of 50.
- Search can leave out titles already on your list; details include the next episode, related
  titles and recommendations, each with your entry.
- Saving answers with the entry before and after, and the replaced notes; removing answers with
  what was removed.
- Fixed: details and search asked for `averageScore`, which AniList no longer has.
- The rate limit follows AniList's headers instead of a fixed 2.1 seconds between requests, and
  a refused request is tried once more after the wait it asks for.

### Breaking

- The token is read from `ANILIST_TOKEN` or `~/.config/anilist-mcp/token` (see `anilist-mcp
  help`). `ANILIST_ACCESS_TOKEN` and the old credentials file are not read: save the token again.
- The tool names changed, and their arguments: a media ID is always `media_id`; titles are found
  with `anilist_search`.
- Removed: the HTTP transport with OAuth, the Cloudflare and Netlify hosting, the browser approval
  pages, `setup`, `connect`, `config` and `smoke`. Use your harness's own `mcp add` command.
- Removed the preview and `confirmation_id` step: tools carry MCP annotations instead, so the
  harness asks before writes as it does for any tool. `dry_run` and `bulk_update_entries` are
  gone too.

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
