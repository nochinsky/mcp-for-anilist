// anilist-mcp is an MCP server for your AniList anime and manga lists: an AI harness starts it
// and talks to it over stdin and stdout.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nochinsky/anilist-manager-mcp/internal/anilist"
	"github.com/nochinsky/anilist-manager-mcp/internal/mcp"
)

// version is set at release (go build -ldflags "-X main.version=...").
var version = "2.0.0"

const usage = `anilist-mcp %s: an MCP server for your AniList anime and manga lists.

Usage:
  anilist-mcp          serve MCP on stdin and stdout (your AI harness runs this)
  anilist-mcp whoami   check the token: print the AniList user it belongs to
  anilist-mcp version  print the version

The token is read from $ANILIST_TOKEN, or else from
  %s

To make one: on AniList, Settings → Developer → Create New Client, with the redirect URL
https://anilist.co/api/v2/oauth/pin. Then open
https://anilist.co/api/v2/oauth/authorize?client_id=YOUR_CLIENT_ID&response_type=token
approve it, and save the token it shows in that file%s Tokens last a year.
`

const saveToken = `:
  mkdir -p %s && (umask 077 && cat > %s)
(paste, press Enter, then Ctrl+D).`

func main() {
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "":
		os.Exit(serve())
	case "whoami":
		os.Exit(whoami())
	case "version", "-version", "--version":
		fmt.Println(version)
	case "help", "-h", "-help", "--help":
		file := tokenFile()
		save := " with a text editor."
		if runtime.GOOS != "windows" {
			save = fmt.Sprintf(saveToken, filepath.Dir(file), file)
		}
		fmt.Printf(usage, version, file, save)
	default:
		fmt.Fprintf(os.Stderr, "anilist-mcp: unknown command %q (see anilist-mcp help)\n", cmd)
		os.Exit(2)
	}
}

func serve() int {
	if info, err := os.Stdin.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
		fmt.Fprintln(os.Stderr, "anilist-mcp speaks MCP on stdin and stdout: add it to your AI harness "+
			"(see anilist-mcp help). Ctrl+D quits.")
	}
	a := anilist.New(client())
	server := &mcp.Server{Name: "anilist", Version: version, Instructions: anilist.Instructions, Tools: a.Tools()}
	if err := server.Serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "anilist-mcp:", err)
		return 1
	}
	return 0
}

func whoami() int {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	v, err := anilist.New(client()).Viewer(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "anilist-mcp:", err)
		return 1
	}
	fmt.Printf("%s (%s), scores in %s\n", v.Name, v.SiteURL, v.MediaListOptions.ScoreFormat)
	if os.Getenv("ANILIST_TOKEN") == "" {
		if info, err := os.Stat(tokenFile()); err == nil && info.Mode().Perm()&0o077 != 0 {
			fmt.Fprintf(os.Stderr, "warning: others can read %s; fix it with: chmod 600 %[1]s\n", tokenFile())
		}
	}
	return 0
}

func client() *anilist.Client {
	return anilist.NewClient(token, "anilist-mcp/"+version+" (+https://github.com/nochinsky/anilist-manager-mcp)")
}

// tokenFile is where the token is kept: ~/.config/anilist-mcp/token on Linux.
func tokenFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "anilist-mcp", "token")
}

// token is $ANILIST_TOKEN, or the token file's first line.
func token() (string, error) {
	if t := clean(os.Getenv("ANILIST_TOKEN")); t != "" {
		return t, nil
	}
	f, err := os.Open(tokenFile())
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("no AniList token: set ANILIST_TOKEN or save one in %s (see anilist-mcp help)", tokenFile())
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	line, _ := bufio.NewReader(f).ReadString('\n')
	if t := clean(line); t != "" {
		return t, nil
	}
	return "", fmt.Errorf("%s is empty: save an AniList token in it (see anilist-mcp help)", tokenFile())
}

func clean(t string) string {
	t = strings.TrimSpace(t)
	if len(t) > 7 && strings.EqualFold(t[:7], "bearer ") {
		t = strings.TrimSpace(t[7:])
	}
	return t
}
