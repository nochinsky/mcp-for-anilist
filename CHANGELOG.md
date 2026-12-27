# Changelog

## Unreleased

### Changed
- The license is now Apache 2.0 + NO CLAUDE (Apache 2.0 terms for everyone except Anthropic);
  1.1.0 and earlier stay under MIT.
- `anilist_remove` takes up to 20 titles at once, not 50: AniList counts every deletion against
  its rate limit, 30 a minute at the moment, so a longer call stopped partway.

### Fixed
- macOS: the README saved the token where the program doesn't look for it, and the command in
  `mcp-for-anilist help` broke on the space in the path.
- Windows: `whoami` always warned that others can read the token.
- When a saved entry would show nowhere on AniList and showing it again failed, the reply said
  it was shown; it now says that showing it failed.
- `anilist_schedule`'s `all` says that adult titles appear only when they are on your list.

## 1.1.0 — 2026-12-14

### Added
- `anilist_search` takes a `season` (`WINTER`, `SPRING`, `SUMMER`, `FALL`) with `year`, for
  "what's airing this season". AniList counts December in the next year's winter.

## 1.0.0 — 2026-12-14

The first release as mcp-for-anilist (formerly anilist-manager-mcp): rewritten in Go as one program,
with no Node needed.

- Ten tools covering your list (entries, scores, custom lists, favourites, reviews) and
  browsing (search, details, the airing schedule, other users' lists). The social side
  (activity, messages, follows, the forum) is left out.
- MCP 2026-07-28, and the older versions back to 2024-11-05.
- Read tools are marked read-only and the rest destructive; every change replies with what
  was there before.
