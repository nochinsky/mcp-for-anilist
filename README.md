# anilist-mcp

[![CI](https://github.com/nochinsky/anilist-manager-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/nochinsky/anilist-manager-mcp/actions/workflows/ci.yml)

An unofficial [MCP](https://modelcontextprotocol.io) server for [AniList](https://anilist.co):
ask your AI harness what you're watching, what to read next, or to mark an episode watched.

- **One small program.** A static binary, standard library only. Your harness starts it and
  talks to it over stdin and stdout; it opens no port.
- **Six tools, compact answers.** A list page of 100 entries is about 6,000 characters, so it
  leaves room in a model's context for the conversation.
- **Careful with your list.** Changes touch only the fields asked for and return the entry before
  and after. Deleting is marked destructive, so harnesses ask you first.

## Install

With Go 1.24 or later:

```sh
go install github.com/nochinsky/anilist-manager-mcp/cmd/anilist-mcp@latest
```

This puts `anilist-mcp` in `~/go/bin` (or `$GOBIN`); make sure that's on your `PATH`.

## Sign in

anilist-mcp needs an AniList access token, read from `$ANILIST_TOKEN` or else from a file
(`~/.config/anilist-mcp/token` on Linux; `anilist-mcp help` shows where on your system).

1. In AniList's [developer settings](https://anilist.co/settings/developer), create an
   application with any name and the redirect URL `https://anilist.co/api/v2/oauth/pin`.
2. Open `https://anilist.co/api/v2/oauth/authorize?client_id=YOUR_CLIENT_ID&response_type=token`
   and approve. AniList shows your token.
3. Save it where only you can read it, then check it:

```sh
mkdir -p ~/.config/anilist-mcp && (umask 077 && cat > ~/.config/anilist-mcp/token)
# paste the token, press Enter, then Ctrl+D
anilist-mcp whoami
```

Tokens last a year (`whoami` says until when). When one expires, make a new one the same way.

## Connect your harness

```sh
claude mcp add --scope user anilist -- anilist-mcp   # Claude Code
codex mcp add anilist -- anilist-mcp                 # Codex
pi mcp add anilist -- anilist-mcp                    # Pi
```

Any other MCP client takes the usual JSON:

```json
{ "mcpServers": { "anilist": { "command": "anilist-mcp" } } }
```

Use the full path (`command -v anilist-mcp`) if the client doesn't see your shell's `PATH`.
Then ask: *"What am I watching on AniList right now?"*

## Tools

| Tool | |
|---|---|
| `anilist_profile` | Your name, score format, and anime and manga statistics: counts, mean scores, top genres and tags |
| `anilist_library` | Your anime or manga list, 100 entries a page, grouped by status: progress, score, dates, notes |
| `anilist_search` | Find titles by name, or browse by genre, year and format; can leave out what's already on your list |
| `anilist_details` | One title in full: episodes or chapters, studio, tags, next episode, description, sequels and prequels, recommendations |
| `anilist_save` | Add a title, or change its status, progress, volumes, score, rewatches, notes, privacy or dates |
| `anilist_remove` | Delete a title from your list (marked destructive) |

Things to ask: *"I finished Frieren, give it a 9"*, *"Which of my paused anime are closest to
done?"*, *"Recommend three manga like my top-rated ones that aren't on my list."*

## How it treats your list

- `anilist_save` sends only the fields given, never nulls for the rest. It refuses what can't
  be meant: progress past the last episode, a score that doesn't fit your score format (it never
  converts one), volumes for an anime, adding a title without a status. Its answer has the entry
  before and after, and the old notes when they were replaced, so any change can be undone.
- `anilist_remove` answers with everything the entry had.
- Read tools are marked read-only, `anilist_save` as a write and `anilist_remove` as
  destructive (tool annotations), so a harness can ask you before changes.
- A write whose answer is lost (network trouble, an AniList error) is never retried: you're told
  it may or may not have happened, so the model reads the entry first.
- Requests go one at a time and follow AniList's rate limit (30 to 90 a minute): when it's used
  up, the next request waits for it, up to about a minute.
- Your list includes entries you hid from the status lists (kept in custom lists only).
- The token is sent only to `graphql.anilist.co` (redirects aren't followed) and is never logged
  or shown.

## Development

```sh
go test ./...                         # no network
go vet ./... && gofmt -l .
go run ./cmd/anilist-mcp whoami       # with your token
```

`internal/mcp` is the protocol: JSON-RPC lines over stdio, tools only. It speaks MCP 2026-07-28
(stateless, with `server/discover`) and the earlier handshake versions back to 2024-11-05, so
current and older harnesses both work. `internal/anilist` is the GraphQL client and the tools.
Standard library only.

This project is not affiliated with AniList. It follows the
[AniList API terms](https://docs.anilist.co/guide/terms-of-use): free, non-commercial, no data
kept.

## License

MIT
