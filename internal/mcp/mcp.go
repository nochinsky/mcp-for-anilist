// Package mcp is a Model Context Protocol server over stdio: JSON-RPC 2.0 messages, one per
// line, on stdin and stdout. It serves tools and nothing else, which is all a tool server needs.
//
// It speaks both eras of the protocol: modern clients (2026-07-28) send their protocol version
// in every request's _meta and may first ask server/discover; legacy clients (2025-11-25 and
// earlier) open with an initialize handshake.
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
	"time"
)

// Protocol versions this server speaks, newest first.
var (
	Modern = []string{"2026-07-28"}
	Legacy = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}
)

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

	grace time.Duration // shutdownGrace, unless a test shortens it
}

// JSON-RPC and MCP error codes.
const (
	parseError         = -32700
	methodNotFound     = -32601
	invalidParams      = -32602
	unsupportedVersion = -32022
)

// shutdownGrace is how long calls still running when the input ends may take to finish before
// they are cancelled: the client is shutting the server down and waits only briefly.
const shutdownGrace = 5 * time.Second

// listTTL is how long a client may cache the tool list (it never changes while the server runs).
const listTTL = time.Hour

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type conn struct {
	server  *Server
	mu      sync.Mutex // one message at a time on w
	w       io.Writer
	grace   time.Duration
	calls   sync.WaitGroup
	running sync.Map // request id → context.CancelFunc
}

// Serve answers the messages read from r on w until r ends. Tool calls run concurrently; when r
// ends, the ones still running get a moment to finish and answer, then are cancelled.
func (s *Server) Serve(r io.Reader, w io.Writer) error {
	c := &conn{server: s, w: w, grace: shutdownGrace}
	if s.grace > 0 {
		c.grace = s.grace
	}
	in := bufio.NewReader(r)
	for {
		line, err := in.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			c.handle(line)
		}
		if err != nil {
			c.shutdown()
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func (c *conn) shutdown() {
	finished := make(chan struct{})
	go func() { c.calls.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(c.grace):
		c.running.Range(func(_, cancel any) bool { cancel.(context.CancelFunc)(); return true })
		<-finished
	}
}

func (c *conn) handle(line []byte) {
	var m message
	if err := json.Unmarshal(line, &m); err != nil {
		c.fail(json.RawMessage("null"), parseError, "not a JSON-RPC message: "+err.Error(), nil)
		return
	}
	if m.Method == "" {
		return // a response; this server sends no requests
	}
	request := len(m.ID) > 0 && string(m.ID) != "null"
	if m.Method == "notifications/cancelled" {
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			if cancel, ok := c.running.Load(string(p.RequestID)); ok {
				cancel.(context.CancelFunc)()
			}
		}
		return
	}
	if !request {
		return // other notifications (initialized, ...) need nothing from a tool server
	}

	// A request naming its protocol version in _meta is modern: answered on its own, statelessly.
	var p struct {
		Meta struct {
			Version      *string         `json:"io.modelcontextprotocol/protocolVersion"`
			Capabilities json.RawMessage `json:"io.modelcontextprotocol/clientCapabilities"`
		} `json:"_meta"`
	}
	json.Unmarshal(m.Params, &p)
	modern := p.Meta.Version != nil
	switch {
	case modern && !slices.Contains(Modern, *p.Meta.Version):
		c.fail(m.ID, unsupportedVersion, "Unsupported protocol version", map[string]any{
			"supported": append(slices.Clone(Modern), Legacy...), "requested": *p.Meta.Version})
		return
	case modern && len(p.Meta.Capabilities) == 0:
		c.fail(m.ID, invalidParams, "_meta needs io.modelcontextprotocol/clientCapabilities", nil)
		return
	case !modern && m.Method == "server/discover":
		c.fail(m.ID, invalidParams, "_meta needs io.modelcontextprotocol/protocolVersion", nil)
		return
	}

	switch m.Method {
	case "server/discover":
		c.answer(m.ID, modern, c.cacheable(map[string]any{
			"supportedVersions": append(slices.Clone(Modern), Legacy...),
			"capabilities":      map[string]any{"tools": map[string]any{}},
			"instructions":      c.server.Instructions,
		}))
	case "initialize":
		c.answer(m.ID, false, c.initialize(m.Params))
	case "ping": // legacy
		c.answer(m.ID, modern, map[string]any{})
	case "tools/list":
		result := map[string]any{"tools": c.server.Tools}
		if modern {
			result = c.cacheable(result)
		}
		c.answer(m.ID, modern, result)
	case "tools/call":
		c.call(m, modern)
	default:
		c.fail(m.ID, methodNotFound, "unknown method "+m.Method, nil)
	}
}

func (c *conn) initialize(params json.RawMessage) map[string]any {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	json.Unmarshal(params, &p)
	version := Legacy[0]
	if slices.Contains(Legacy, p.ProtocolVersion) {
		version = p.ProtocolVersion
	}
	result := map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      c.info(),
	}
	if c.server.Instructions != "" {
		result["instructions"] = c.server.Instructions
	}
	return result
}

func (c *conn) cacheable(result map[string]any) map[string]any {
	result["ttlMs"] = listTTL.Milliseconds()
	result["cacheScope"] = "public" // the same for every user
	return result
}

func (c *conn) info() map[string]string {
	return map[string]string{"name": c.server.Name, "version": c.server.Version}
}

func (c *conn) call(m message, modern bool) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(m.Params, &p); err != nil {
		c.fail(m.ID, invalidParams, "tools/call: "+err.Error(), nil)
		return
	}
	i := slices.IndexFunc(c.server.Tools, func(t Tool) bool { return t.Name == p.Name })
	if i < 0 {
		c.fail(m.ID, invalidParams, "unknown tool "+p.Name, nil)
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
			return // cancelled: the client expects no answer
		}
		if err != nil {
			text = err.Error()
		}
		c.answer(m.ID, modern, map[string]any{
			"content": []map[string]string{{"type": "text", "text": text}},
			"isError": err != nil,
		})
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

// answer sends a result; a modern one says it is complete and who answered.
func (c *conn) answer(id json.RawMessage, modern bool, result map[string]any) {
	if modern {
		result["resultType"] = "complete"
		result["_meta"] = map[string]any{"io.modelcontextprotocol/serverInfo": c.info()}
	}
	c.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (c *conn) fail(id json.RawMessage, code int, msg string, data any) {
	c.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": rpcError{code, msg, data}})
}

func (c *conn) send(msg map[string]any) {
	data, err := json.Marshal(msg) // escapes newlines inside strings: one message, one line
	if err != nil {
		data, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": msg["id"],
			"error": rpcError{Code: -32603, Message: "cannot encode the result: " + err.Error()}})
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.w.Write(append(data, '\n'))
}
