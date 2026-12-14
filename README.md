# anilist-mcp

[![CI](https://github.com/nochinsky/anilist-manager-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/nochinsky/anilist-manager-mcp/actions/workflows/ci.yml)

An [MCP](https://modelcontextprotocol.io) server for [AniList](https://anilist.co). It lets
Claude Code, Codex, Pi or any other MCP client read and edit your anime and manga list.

It covers your list (entries, scores, custom lists, favourites, reviews) and browsing (search,
details, the airing schedule, other users' lists). It leaves out the social side: activity,
messages, follows and the forum.

## Install

```sh
go install github.com/nochinsky/anilist-manager-mcp/cmd/anilist-mcp@latest
```

This needs Go 1.24 or later. Without Go, download a binary from
[Releases](https://github.com/nochinsky/anilist-manager-mcp/releases) and put it on your `PATH`.
On macOS, run `xattr -d com.apple.quarantine anilist-mcp` once.

## Sign in

1. In AniList's [developer settings](https://anilist.co/settings/developer), create an
   application. Any name works; set the redirect URL to `https://anilist.co/api/v2/oauth/pin`.
2. Open `https://anilist.co/api/v2/oauth/authorize?client_id=YOUR_CLIENT_ID&response_type=token`
   and approve. AniList shows you a token.
3. Save the token and check it:

```sh
mkdir -p ~/.config/anilist-mcp && (umask 077 && cat > ~/.config/anilist-mcp/token)
# paste the token, press Enter, then Ctrl+D
anilist-mcp whoami
```

You can also set `ANILIST_TOKEN` instead. `anilist-mcp help` shows where the file goes on macOS
and Windows. Tokens last a year.

## Add it to your client

```sh
claude mcp add --scope user anilist -- anilist-mcp
codex mcp add anilist -- anilist-mcp
pi mcp add anilist -- anilist-mcp
```

Other clients:

```json
{ "mcpServers": { "anilist": { "command": "anilist-mcp" } } }
```

If the client can't find it, use the full path from `command -v anilist-mcp`.

## Tools

| Tool | What it does |
|---|---|
| `anilist_profile` | Score format, custom lists, favourites and stats |
| `anilist_library` | A list, 100 entries a page, by status or custom list |
| `anilist_search` | Anime, manga, characters, staff and studios |
| `anilist_details` | One title, character, staff member, studio or review |
| `anilist_schedule` | Episodes airing in the next few days |
| `anilist_save` | Add a title or change its entry, for up to 50 titles at once |
| `anilist_favourite` | Add, remove or reorder favourites |
| `anilist_review` | Write or edit a review |
| `anilist_vote` | Vote on a review or a recommendation |
| `anilist_remove` | Delete entries, a review or a custom list |

The profile and list tools default to your own account; give them a user name to read someone
else's.

## Notes

- Every change replies with what was there before, so it can be undone.
- Read tools are marked read-only and the rest destructive, so your client can ask before a
  change.
- List scores use your own score format and are never converted.
- AniList allows 30 to 90 requests a minute. When the limit is hit, the server waits up to 40
  seconds, then gives up and says when to try again.
- The token is only ever sent to `graphql.anilist.co`.

## Development

```sh
go test ./...
go vet ./... && gofmt -l .
```

Standard library only. `internal/mcp` is the protocol (MCP 2026-07-28, and the older versions
back to 2024-11-05); `internal/anilist` is the AniList client and the tools.

Not affiliated with AniList. Use follows the [AniList API terms](https://docs.anilist.co/guide/terms-of-use).

## License

MIT
