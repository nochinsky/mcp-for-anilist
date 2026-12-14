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
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &Server{Name: "test", Version: "1.0", Instructions: "Use them well.", Tools: tools}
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
	if v := s.recv()["result"].(map[string]any)["protocolVersion"]; v != Versions[0] {
		t.Errorf("an unknown version is answered with the newest: %v", v)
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
