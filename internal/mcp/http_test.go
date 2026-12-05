package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// post sends one message to the HTTP endpoint the way foreman-vr's mcpclient
// does: JSON body, both Accept types and the protocol version header.
func post(t *testing.T, url, body string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

// stdio runs the same messages through Serve and returns its response lines.
func stdio(t *testing.T, s *Server, messages []string) []string {
	t.Helper()
	var out bytes.Buffer
	in := strings.Join(messages, "\n") + "\n"
	if err := s.Serve(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(out.String()), "\n")
}

func TestHTTPMatchesStdio(t *testing.T) {
	s, _ := newTestServer(time.Now())
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	// The shapes foreman-vr's mcpclient sends for CallTool("sessions").
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"foreman-vr","version":"0"}}}`
	initialized := `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"sessions","arguments":{"active":true}}}`

	want := stdio(t, s, []string{initialize, initialized, call})
	if len(want) != 2 {
		t.Fatalf("stdio gave %d responses, want 2", len(want))
	}

	resp, got := post(t, srv.URL+"/mcp", initialize)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("initialize: %s %q", resp.Status, resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("Mcp-Session-Id") != "" {
		t.Error("server issued a session id; it should be stateless")
	}
	if string(got) != want[0] {
		t.Errorf("initialize over HTTP = %s\nover stdio = %s", got, want[0])
	}

	if resp, body := post(t, srv.URL+"/mcp", initialized); resp.StatusCode != http.StatusAccepted || len(body) != 0 {
		t.Errorf("notification: %s with body %q, want 202 and no body", resp.Status, body)
	}

	resp, got = post(t, srv.URL+"/mcp", call)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/call: %s", resp.Status)
	}
	if string(got) != want[1] {
		t.Errorf("tools/call over HTTP = %s\nover stdio = %s", got, want[1])
	}

	var rpc struct {
		Result callToolResult `json:"result"`
	}
	if err := json.Unmarshal(got, &rpc); err != nil {
		t.Fatal(err)
	}
	var res sessionsResult
	if err := json.Unmarshal([]byte(rpc.Result.Content[0].Text), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Sessions) != 1 || res.Sessions[0].SessionID != "live" || res.Sessions[0].Mailbox != "k1.live" {
		t.Errorf("active sessions = %+v, want the live one", res.Sessions)
	}
}

func TestHTTPMalformedJSONIsParseError(t *testing.T) {
	s, _ := newTestServer(time.Now())
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	resp, body := post(t, srv.URL+"/mcp", `{"jsonrpc":`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %s", resp.Status)
	}
	var rpc response
	if err := json.Unmarshal(body, &rpc); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	if rpc.Error == nil || rpc.Error.Code != codeParse {
		t.Errorf("response = %s, want a %d parse error", body, codeParse)
	}
}

func TestHTTPHealthz(t *testing.T) {
	s, _ := newTestServer(time.Now())
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("healthz = %s", resp.Status)
	}
}
