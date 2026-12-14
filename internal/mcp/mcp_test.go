package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"
)

type session struct {
	t    *testing.T
	in   *io.PipeWriter
	out  *bufio.Scanner
	done chan error
}

func serve(t *testing.T, tools ...Tool) *session {
	t.Helper()
	return serveWith(t, 0, tools...)
}

func serveWith(t *testing.T, grace time.Duration, tools ...Tool) *session {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &Server{Name: "test", Version: "1.0", Instructions: "Use them well.", Tools: tools, grace: grace}
	done := make(chan error, 1)
	go func() { done <- s.Serve(inR, outW); outW.Close() }()
	t.Cleanup(func() { inW.Close() })
	return &session{t: t, in: inW, out: bufio.NewScanner(outR), done: done}
}

func (s *session) send(line string) {
	s.t.Helper()
	if _, err := io.WriteString(s.in, line+"\n"); err != nil {
		s.t.Fatal(err)
	}
}

func (s *session) recv() map[string]any {
	s.t.Helper()
	got := make(chan map[string]any, 1)
	go func() {
		var m map[string]any
		if s.out.Scan() {
			json.Unmarshal(s.out.Bytes(), &m)
		}
		got <- m
	}()
	select {
	case m := <-got:
		return m
	case <-time.After(5 * time.Second):
		s.t.Fatal("no reply")
		return nil
	}
}

var echo = Tool{
	Name: "echo", Description: "Says it back.", InputSchema: json.RawMessage(`{"type": "object"}`),
	Annotations: Annotations{ReadOnly: true},
	Run: func(_ context.Context, args json.RawMessage) (string, error) {
		var p struct{ Text string }
		json.Unmarshal(args, &p)
		if p.Text == "" {
			return "", errors.New("text is required")
		}
		if p.Text == "panic" {
			panic("boom")
		}
		return p.Text, nil
	},
}

func TestInitializeAndList(t *testing.T) {
	s := serve(t, echo)
	s.send(`{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "c", "version": "1"}}}`)
	r := s.recv()["result"].(map[string]any)
	if r["protocolVersion"] != "2025-06-18" || r["instructions"] != "Use them well." || r["serverInfo"].(map[string]any)["name"] != "test" {
		t.Errorf("initialize: %v", r)
	}
	s.send(`{"jsonrpc": "2.0", "id": 2, "method": "initialize", "params": {"protocolVersion": "1999-01-01"}}`)
	if r := s.recv()["result"].(map[string]any); r["protocolVersion"] != Legacy[0] || r["resultType"] != nil {
		t.Errorf("an unknown version is answered with the newest legacy one, in the legacy shape: %v", r)
	}
	s.send(`{"jsonrpc": "2.0", "method": "notifications/initialized"}`) // no reply
	s.send(`{"jsonrpc": "2.0", "id": "a", "method": "tools/list"}`)
	m := s.recv()
	if m["id"] != "a" {
		t.Errorf("a notification got a reply, or the id changed: %v", m)
	}
	tools := m["result"].(map[string]any)["tools"].([]any)
	tool := tools[0].(map[string]any)
	if len(tools) != 1 || tool["name"] != "echo" || tool["annotations"].(map[string]any)["readOnlyHint"] != true ||
		tool["annotations"].(map[string]any)["destructiveHint"] != false {
		t.Errorf("tools: %v", tools)
	}
}

func TestCall(t *testing.T) {
	s := serve(t, echo)
	for _, c := range []struct{ args, text string }{
		{`{"text": "hi"}`, "hi"},
		{`{}`, "text is required"},
		{`{"text": "panic"}`, "internal error in echo: boom"},
	} {
		s.send(`{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": {"name": "echo", "arguments": ` + c.args + `}}`)
		r := s.recv()["result"].(map[string]any)
		text := r["content"].([]any)[0].(map[string]any)["text"]
		if text != c.text || r["isError"] != (c.text != "hi") {
			t.Errorf("%s: %v", c.args, r)
		}
	}
	s.send(`{"jsonrpc": "2.0", "id": 8, "method": "tools/call", "params": {"name": "nope"}}`)
	if e := s.recv()["error"].(map[string]any); e["code"] != float64(invalidParams) {
		t.Errorf("unknown tool: %v", e)
	}
}

func TestProtocolErrors(t *testing.T) {
	s := serve(t)
	s.send(`not json`)
	if m := s.recv(); m["id"] != nil || m["error"].(map[string]any)["code"] != float64(parseError) {
		t.Errorf("parse error: %v", m)
	}
	s.send(`{"jsonrpc": "2.0", "id": 1, "method": "resources/list"}`)
	if m := s.recv(); m["error"].(map[string]any)["code"] != float64(methodNotFound) {
		t.Errorf("unknown method: %v", m)
	}
	s.send(`{"jsonrpc": "2.0", "id": 2, "method": "ping"}`)
	if m := s.recv(); m["id"] != float64(2) || m["result"] == nil {
		t.Errorf("ping: %v", m)
	}
}

func TestCancel(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	slow := Tool{Name: "slow", InputSchema: json.RawMessage(`{"type": "object"}`),
		Run: func(ctx context.Context, _ json.RawMessage) (string, error) {
			close(started)
			<-ctx.Done()
			close(stopped)
			return "too late", nil
		}}
	s := serve(t, slow, echo)
	s.send(`{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "slow"}}`)
	<-started
	s.send(`{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": {"requestId": 1, "reason": "user"}}`)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the call was not cancelled")
	}
	// A cancelled call gets no reply: the next one is the echo's.
	s.send(`{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": {"name": "echo", "arguments": {"text": "next"}}}`)
	if m := s.recv(); m["id"] != float64(2) {
		t.Errorf("got %v", m)
	}
}

func TestEndOfInputLetsCallsFinish(t *testing.T) {
	release := make(chan struct{})
	slow := Tool{Name: "slow", InputSchema: json.RawMessage(`{"type": "object"}`),
		Run: func(context.Context, json.RawMessage) (string, error) { <-release; return "done", nil }}
	s := serve(t, slow)
	s.send(`{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "slow"}}`)
	s.in.Close()
	select {
	case <-s.done:
		t.Fatal("Serve returned before the call finished")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if m := s.recv(); m["id"] != float64(1) {
		t.Errorf("got %v", m)
	}
	if err := <-s.done; err != nil {
		t.Errorf("Serve: %v", err)
	}
}

const modernMeta = `"_meta": {"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": {}}`

func TestModernRequests(t *testing.T) {
	s := serve(t, echo)
	s.send(`{"jsonrpc": "2.0", "id": 1, "method": "server/discover", "params": {` + modernMeta + `}}`)
	r := s.recv()["result"].(map[string]any)
	if r["resultType"] != "complete" || r["instructions"] != "Use them well." || r["cacheScope"] != "public" ||
		r["ttlMs"] != float64(time.Hour.Milliseconds()) || r["capabilities"].(map[string]any)["tools"] == nil ||
		r["supportedVersions"].([]any)[0] != "2026-07-28" ||
		r["_meta"].(map[string]any)["io.modelcontextprotocol/serverInfo"].(map[string]any)["name"] != "test" {
		t.Errorf("discover: %v", r)
	}
	// No handshake: a tool call stands on its own.
	s.send(`{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": {"name": "echo", "arguments": {"text": "hi"}, ` + modernMeta + `}}`)
	r = s.recv()["result"].(map[string]any)
	if r["resultType"] != "complete" || r["isError"] != false || r["_meta"] == nil {
		t.Errorf("call: %v", r)
	}
	s.send(`{"jsonrpc": "2.0", "id": 3, "method": "tools/list", "params": {` + modernMeta + `}}`)
	if r := s.recv()["result"].(map[string]any); r["ttlMs"] == nil || r["resultType"] != "complete" {
		t.Errorf("list: %v", r)
	}
}

func TestModernErrors(t *testing.T) {
	s := serve(t, echo)
	s.send(`{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": {"_meta": {"io.modelcontextprotocol/protocolVersion": "2099-01-01", "io.modelcontextprotocol/clientCapabilities": {}}}}`)
	e := s.recv()["error"].(map[string]any)
	data, _ := e["data"].(map[string]any)
	if e["code"] != float64(unsupportedVersion) || data["requested"] != "2099-01-01" || data["supported"].([]any)[0] != "2026-07-28" {
		t.Errorf("unsupported version: %v", e)
	}
	s.send(`{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {"_meta": {"io.modelcontextprotocol/protocolVersion": "2026-07-28"}}}`)
	if e := s.recv()["error"].(map[string]any); e["code"] != float64(invalidParams) {
		t.Errorf("no capabilities: %v", e)
	}
	// A legacy client probed with server/discover gets an error, and falls back to initialize.
	s.send(`{"jsonrpc": "2.0", "id": 3, "method": "server/discover"}`)
	if e := s.recv()["error"].(map[string]any); e["code"] != float64(invalidParams) {
		t.Errorf("discover without a version: %v", e)
	}
}

func TestShutdownCancelsCallsThatDontFinish(t *testing.T) {
	stuck := Tool{Name: "stuck", InputSchema: json.RawMessage(`{"type": "object"}`),
		Run: func(ctx context.Context, _ json.RawMessage) (string, error) { <-ctx.Done(); return "", ctx.Err() }}
	s := serveWith(t, 50*time.Millisecond, stuck)
	s.send(`{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "stuck"}}`)
	s.in.Close()
	select {
	case err := <-s.done:
		if err != nil {
			t.Errorf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after the grace period")
	}
}
