// mcp-for-anilist is an unofficial MCP server for AniList: an AI harness starts it and talks to it
// over stdin and stdout, to read and change the user's anime and manga lists.
package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/nochinsky/mcp-for-anilist/internal/anilist"
	"github.com/nochinsky/mcp-for-anilist/internal/mcp"
)

const usage = `mcp-for-anilist %s: an unofficial MCP server for AniList.

Usage:
  mcp-for-anilist          serve MCP on stdin and stdout (your AI harness runs this)
  mcp-for-anilist whoami   check the token: the AniList user it belongs to, and when it expires
  mcp-for-anilist version  print the version

The token is read from $ANILIST_TOKEN, or else from
  %s

To make one: at https://anilist.co/settings/developer, create an application with the redirect
URL https://anilist.co/api/v2/oauth/pin. Then open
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
		fmt.Println(version())
	case "help", "-h", "-help", "--help":
		file := tokenFile()
		save := " with a text editor."
		if runtime.GOOS != "windows" {
			save = fmt.Sprintf(saveToken, shellQuote(filepath.Dir(file)), shellQuote(file))
		}
		fmt.Printf(usage, version(), file, save)
	default:
		fmt.Fprintf(os.Stderr, "mcp-for-anilist: unknown command %q (see mcp-for-anilist help)\n", cmd)
		os.Exit(2)
	}
}

// version is the module version Go stamped into the binary: the tag it was installed at, or a
// pseudo-version naming the commit it was built from.
func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func serve() int {
	if info, err := os.Stdin.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
		fmt.Fprintln(os.Stderr, "mcp-for-anilist speaks MCP on stdin and stdout: add it to your AI harness "+
			"(see mcp-for-anilist help). Ctrl+D quits.")
	}
	a := anilist.New(client())
	server := &mcp.Server{Name: "mcp-for-anilist", Version: version(), Instructions: anilist.Instructions, Tools: a.Tools()}
	if err := server.Serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "mcp-for-anilist:", err)
		return 1
	}
	return 0
}

func whoami() int {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	v, err := anilist.New(client()).Viewer(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcp-for-anilist:", err)
		return 1
	}
	fmt.Printf("%s (%s), scores in %s\n", v.Name, v.SiteURL, v.MediaListOptions.ScoreFormat)
	t, _ := token()
	if exp := expiry(t); !exp.IsZero() {
		fmt.Printf("The token expires on %s.\n", exp.Format("2 January 2006"))
		if time.Until(exp) < 30*24*time.Hour {
			fmt.Fprintln(os.Stderr, "warning: that's soon; make a new one (see mcp-for-anilist help)")
		}
	}
	if os.Getenv("ANILIST_TOKEN") == "" && runtime.GOOS != "windows" { // Go makes up the permissions there
		if info, err := os.Stat(tokenFile()); err == nil && info.Mode().Perm()&0o077 != 0 {
			fmt.Fprintf(os.Stderr, "warning: others can read %s; fix it with: chmod 600 %s\n", tokenFile(), shellQuote(tokenFile()))
		}
	}
	return 0
}

// shellQuote quotes a path to paste into a shell: on macOS, the token's has a space in it.
func shellQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// expiry is when a token expires: AniList's tokens are JWTs whose payload says so. The zero
// time if it can't tell.
func expiry(token string) time.Time {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct{ Exp int64 }
	if err != nil || json.Unmarshal(payload, &claims) != nil || claims.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(claims.Exp, 0)
}

func client() *anilist.Client {
	return anilist.NewClient(token, "mcp-for-anilist/"+version()+" (+https://github.com/nochinsky/mcp-for-anilist)")
}

// tokenFile is where the token is kept: ~/.config/mcp-for-anilist/token on Linux.
func tokenFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "mcp-for-anilist", "token")
}

// token is $ANILIST_TOKEN, or the token file's first line.
func token() (string, error) {
	if t := clean(os.Getenv("ANILIST_TOKEN")); t != "" {
		return t, nil
	}
	f, err := os.Open(tokenFile())
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("no AniList token: set ANILIST_TOKEN or save one in %s (see mcp-for-anilist help)", tokenFile())
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	line, _ := bufio.NewReader(f).ReadString('\n')
	if t := clean(line); t != "" {
		return t, nil
	}
	return "", fmt.Errorf("%s is empty: save an AniList token in it (see mcp-for-anilist help)", tokenFile())
}

func clean(t string) string {
	t = strings.TrimSpace(t)
	if len(t) > 7 && strings.EqualFold(t[:7], "bearer ") {
		t = strings.TrimSpace(t[7:])
	}
	return t
}
