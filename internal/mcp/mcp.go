// Package mcp is a Model Context Protocol server over stdio: JSON-RPC 2.0 messages, one per
// line, on stdin and stdout. It serves tools and nothing else, which is all a tool server needs.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sync"
)

// Versions are the protocol versions this server speaks, newest first.
var Versions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// Annotations tell a client what a tool does, so it can decide when to ask the user first.
type Annotations struct {
	ReadOnly    bool `json:"readOnlyHint"`
	Destructive bool `json:"destructiveHint"` // may delete or overwrite, not only add
	Idempotent  bool `json:"idempotentHint"`  // calling it again with the same arguments changes nothing more
	OpenWorld   bool `json:"openWorldHint"`   // talks to something outside this computer
}

// Tool is one tool: what the client is told about it, and what it does.
type Tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations Annotations     `json:"annotations"`

	// Run does the work. Its error is shown to the model, which can correct itself.
	Run func(ctx context.Context, args json.RawMessage) (string, error) `json:"-"`
}

// Server answers MCP requests.
type Server struct {
	Name         string
	Version      string
	Instructions string // for the model: how to use the tools together
	Tools        []Tool
}

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// JSON-RPC error codes.
const (
	parseError     = -32700
	methodNotFound = -32601
	invalidParams  = -32602
)

type conn struct {
	server *Server
	mu     sync.Mutex // one message at a time on w
	w      io.Writer
	calls  sync.WaitGroup

	running sync.Map // request id → context.CancelFunc
}

// Serve answers the messages read from r on w until r ends. Tool calls run concurrently; when r
// ends, the ones still running finish and answer, like any filter's last input.
func (s *Server) Serve(r io.Reader, w io.Writer) error {
	c := &conn{server: s, w: w}
	in := bufio.NewReader(r)
	for {
		line, err := in.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			c.handle(line)
		}
		if err != nil {
			c.calls.Wait()
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func (c *conn) handle(line []byte) {
	var m message
	if err := json.Unmarshal(line, &m); err != nil {
		c.reply(json.RawMessage("null"), nil, &rpcError{parseError, "not a JSON-RPC message: " + err.Error()})
		return
	}
	request := len(m.ID) > 0 && string(m.ID) != "null"
	switch {
	case m.Method == "": // a response; this server sends no requests
	case m.Method == "initialize":
		c.reply(m.ID, c.initialize(m.Params), nil)
	case m.Method == "ping":
		c.reply(m.ID, struct{}{}, nil)
	case m.Method == "tools/list":
		c.reply(m.ID, map[string]any{"tools": c.server.Tools}, nil)
	case m.Method == "tools/call" && request:
		c.call(m)
	case m.Method == "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			if cancel, ok := c.running.Load(string(p.RequestID)); ok {
				cancel.(context.CancelFunc)()
			}
		}
	case request:
		c.reply(m.ID, nil, &rpcError{methodNotFound, "unknown method " + m.Method})
	}
	// Other notifications (initialized, roots changed, ...) need nothing from a tool server.
}

func (c *conn) initialize(params json.RawMessage) any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	json.Unmarshal(params, &p)
	version := Versions[0]
	if slices.Contains(Versions, p.ProtocolVersion) {
		version = p.ProtocolVersion
	}
	result := map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]string{"name": c.server.Name, "version": c.server.Version},
	}
	if c.server.Instructions != "" {
		result["instructions"] = c.server.Instructions
	}
	return result
}

func (c *conn) call(m message) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(m.Params, &p); err != nil {
		c.reply(m.ID, nil, &rpcError{invalidParams, "tools/call: " + err.Error()})
		return
	}
	i := slices.IndexFunc(c.server.Tools, func(t Tool) bool { return t.Name == p.Name })
	if i < 0 {
		c.reply(m.ID, nil, &rpcError{invalidParams, "unknown tool " + p.Name})
		return
	}
	if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
		p.Arguments = json.RawMessage("{}")
	}
	ctx, cancel := context.WithCancel(context.Background())
	key := string(m.ID)
	c.running.Store(key, cancel)
	c.calls.Add(1)
	go func() {
		defer c.calls.Done()
		defer c.running.Delete(key)
		defer cancel()
		text, err := run(ctx, c.server.Tools[i], p.Arguments)
		if ctx.Err() != nil {
			return // cancelled by the client, which expects no answer
		}
		if err != nil {
			text = err.Error()
		}
		c.reply(m.ID, map[string]any{
			"content": []map[string]string{{"type": "text", "text": text}},
			"isError": err != nil,
		}, nil)
	}()
}

// run runs a tool; a panic becomes its error rather than ending the server.
func run(ctx context.Context, t Tool, args json.RawMessage) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("internal error in %s: %v", t.Name, r)
		}
	}()
	return t.Run(ctx, args)
}

func (c *conn) reply(id json.RawMessage, result any, e *rpcError) {
	out := map[string]any{"jsonrpc": "2.0", "id": id}
	if e != nil {
		out["error"] = e
	} else {
		out["result"] = result
	}
	data, err := json.Marshal(out)
	if err != nil {
		data, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id,
			"error": rpcError{-32603, "cannot encode the result: " + err.Error()}})
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.w.Write(append(data, '\n'))
}
