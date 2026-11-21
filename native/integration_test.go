package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Run after pnpm build. Exercise the same public entry npm uses.
func connect(t *testing.T, args []string, protocol, api string, env ...string) (*mcp.ClientSession, int) {
	t.Helper()
	path, err := filepath.Abs("../build/index.js")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", append([]string{path}, args...)...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "DOKPLOY_URL=" + api,
		"DOKPLOY_API_KEY=test-key", `DOKPLOY_CUSTOM_HEADERS={"x-test":"fixture"}`}, env...)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s, err := client.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, &mcp.ClientSessionOptions{ProtocolVersion: protocol})
	if err != nil {
		t.Fatalf("connect %v: %v (build with pnpm build)", args, err)
	}
	t.Cleanup(func() { s.Close() })
	if got := s.InitializeResult().ProtocolVersion; got != protocol {
		t.Fatalf("negotiated %q, want %q", got, protocol)
	}
	return s, cmd.Process.Pid
}

func tools(t *testing.T, s *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	result, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.NextCursor != "" || len(result.Tools) == 0 {
		t.Fatal("expected one nonempty page")
	}
	m := make(map[string]*mcp.Tool)
	for _, tool := range result.Tools {
		m[tool.Name] = tool
	}
	return m
}

func TestCatalogParity(t *testing.T) {
	for _, test := range []struct {
		name string
		env  []string
	}{
		{"all", nil},
		{"filtered", []string{"DOKPLOY_TOOL_PRESET=core", "DOKPLOY_ENABLED_TAGS= Project , environment", "DOKPLOY_DISABLED_TAGS=ENVIRONMENT"}},
		{"minimal", []string{"DOKPLOY_TOOL_PRESET=minimal"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			node, _ := connect(t, []string{"--internal-worker"}, "2025-11-25", "http://127.0.0.1:1", test.env...)
			idle, pid := connect(t, nil, "2026-07-28", "http://127.0.0.1:1", test.env...)
			want, got := tools(t, node), tools(t, idle)
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("catalog mismatch (Node: %d, native: %d)", len(want), len(got))
			}
			if test.name == "filtered" {
				res, err := idle.CallTool(t.Context(), &mcp.CallToolParams{Name: "application-one"})
				if err == nil && !res.IsError {
					t.Fatal("disabled tool was callable")
				}
			}
			if runtime.GOOS == "linux" && len(children(t, pid)) != 0 {
				t.Fatal("discovery started a worker")
			}
		})
	}
}

func children(t *testing.T, pid int) []string {
	t.Helper()
	files, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", pid))
	if err != nil || len(files) == 0 {
		t.Fatalf("cannot inspect process %d: %v", pid, err)
	}
	var ids []string
	for _, file := range files {
		data, err := os.ReadFile(file)
		if os.IsNotExist(err) {
			continue
		} // Thread ended during enumeration.
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, strings.Fields(string(data))...)
	}
	return ids
}

func TestWorkerLifecycle(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "test-key" || r.Header.Get("x-test") != "fixture" {
			t.Error("missing API headers")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/project.one":
			if r.URL.Query().Get("projectId") != "a/b?" {
				t.Error("incorrect query")
			}
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		case "POST /api/project.create":
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || !reflect.DeepEqual(body, map[string]any{"name": "example"}) {
				t.Error("incorrect validated POST body")
			}
		case "GET /api/project.all":
		case "GET /api/project.homeStats":
			w.WriteHeader(422)
			fmt.Fprint(w, `{"issues":[{"message":"fixture rejection"}]}`)
			return
		default:
			t.Errorf("unexpected API call: %s", r.URL)
		}
		fmt.Fprint(w, `{"apiKey":"must-not-leak","name":"example"}`)
	}))
	defer api.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	defer unblock()
	idle, pid := connect(t, nil, "2026-07-28", api.URL)
	call := func(name string, args map[string]any, wantError bool, text string) error {
		if args == nil {
			args = map[string]any{}
		}
		res, err := idle.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			return err
		}
		if res.IsError != wantError || len(res.Content) != 1 {
			return fmt.Errorf("unexpected %s result: %+v", name, res)
		}
		content := res.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(content, text) || strings.Contains(content, "must-not-leak") {
			return fmt.Errorf("unexpected %s content: %s", name, content)
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- call("project-one", map[string]any{"projectId": "a/b?"}, false, "[REDACTED]") }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("slow call didn't reach fixture: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := call("project-create", map[string]any{"name": "example", "extra": "stripped"}, false, "[REDACTED]"); err != nil {
		t.Fatal(err)
	}
	if err := call("project-create", nil, true, "Input validation error"); err != nil {
		t.Fatal(err)
	}
	if err := call("project-homeStats", nil, true, "fixture rejection"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5500 * time.Millisecond)
	if runtime.GOOS == "linux" && len(children(t, pid)) != 1 {
		t.Fatal("expected one worker while slow request was in flight")
	}
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		deadline := time.Now().Add(10 * time.Second)
		for len(children(t, pid)) != 0 {
			if time.Now().After(deadline) {
				t.Fatal("idle worker did not exit")
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	if err := call("project-all", nil, false, "[REDACTED]"); err != nil {
		t.Fatal(err)
	}
}
