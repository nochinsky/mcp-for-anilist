# MCP for AniList

[![CI](https://github.com/nochinsky/mcp-for-anilist/actions/workflows/ci.yml/badge.svg)](https://github.com/nochinsky/mcp-for-anilist/actions/workflows/ci.yml)

An [MCP](https://modelcontextprotocol.io) server for [AniList](https://anilist.co). It lets
Claude Code, Codex, Pi or any other MCP client read and edit your anime and manga list.

It covers your list (entries, scores, custom lists, favourites, reviews) and browsing (search,
seasonal anime, details, the airing schedule, other users' lists). It leaves out the social
side: activity, messages, follows and the forum.

## Install

```sh
go install github.com/nochinsky/mcp-for-anilist/cmd/mcp-for-anilist@latest
```

This needs Go 1.24 or later, and puts the program in `~/go/bin`. If `mcp-for-anilist help`
then says "command not found", add that folder to your `PATH`: for bash,
`echo 'export PATH="$PATH:$HOME/go/bin"' >> ~/.bashrc`, then open a new terminal. Without Go, download a binary from
[Releases](https://github.com/nochinsky/mcp-for-anilist/releases) and put it on your `PATH`.
On macOS, run `xattr -d com.apple.quarantine mcp-for-anilist` once.

## Sign in

1. In AniList's [developer settings](https://anilist.co/settings/developer), create an
   application. Any name works; set the redirect URL to `https://anilist.co/api/v2/oauth/pin`.
2. Open `https://anilist.co/api/v2/oauth/authorize?client_id=YOUR_CLIENT_ID&response_type=token`
   and approve. AniList shows you a token.
3. Save the token: run the command for your system, paste the token, press Enter, then Ctrl+D.

On Linux:

```sh
mkdir -p ~/.config/mcp-for-anilist && (umask 077 && cat > ~/.config/mcp-for-anilist/token)
```

On macOS:

```sh
mkdir -p ~/Library/"Application Support"/mcp-for-anilist && (umask 077 && cat > ~/Library/"Application Support"/mcp-for-anilist/token)
```

On Windows, save it with a text editor in the file that `mcp-for-anilist help` names.

Then check it with `mcp-for-anilist whoami`.

You can also set `ANILIST_TOKEN` instead. Tokens last a year.

## Add it to your client

```sh
claude mcp add --scope user anilist -- mcp-for-anilist
codex mcp add anilist -- mcp-for-anilist
pi mcp add anilist -- mcp-for-anilist
```

Other clients:

```json
{ "mcpServers": { "anilist": { "command": "mcp-for-anilist" } } }
```

If the client can't find it, use the full path from `command -v mcp-for-anilist`.

## Tools

| Tool | What it does |
|---|---|
| `anilist_profile` | Score format, custom lists, favourites and stats |
| `anilist_library` | A list, 100 entries a page, by status or custom list |
| `anilist_search` | Anime, manga, characters, staff and studios; anime by season |
| `anilist_details` | One title, character, staff member, studio or review |
| `anilist_schedule` | Episodes airing in the next few days |
| `anilist_save` | Add a title or change its entry, for up to 50 titles at once |
| `anilist_favourite` | Add, remove or reorder favourites |
| `anilist_review` | Write or edit a review |
| `anilist_vote` | Vote on a review or a recommendation |
| `anilist_remove` | Delete entries (up to 20 at once), a review or a custom list |

The profile and list tools default to your own account; give them a user name to read someone
else's.

## Notes

- A change to a list entry replies with what was there before, so it can be undone.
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
back to 2024-11-05); `internal/anilist` is the AniList client and the tools. To release, add
an entry to [CHANGELOG.md](CHANGELOG.md) and push a tag `vX.Y.Z`: the release workflow builds
the binaries and uses the entry as the release notes.

Not affiliated with AniList. Use follows the [AniList API terms](https://docs.anilist.co/guide/terms-of-use).

## License

[Apache 2.0 + NO CLAUDE](LICENSE): Apache 2.0 terms for everyone except Anthropic.
