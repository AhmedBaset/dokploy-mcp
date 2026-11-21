// Private stdio implementation of dokploy-mcp.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type catalog struct {
	Server  mcp.Implementation
	Presets map[string]string
	Tools   []struct {
		mcp.Tool
		Tag    string
		Schema json.RawMessage `json:"inputSchema"`
	}
}

func tags(csv string) map[string]bool {
	set := make(map[string]bool)
	for _, tag := range strings.Split(csv, ",") {
		if t := strings.ToLower(strings.TrimSpace(tag)); t != "" {
			set[t] = true
		}
	}
	return set
}

func run(ctx context.Context) error {
	if len(os.Args) != 3 {
		return errors.New("internal stdio helper: run dokploy-mcp")
	}
	for _, key := range []string{"DOKPLOY_URL", "DOKPLOY_API_KEY"} {
		if os.Getenv(key) == "" {
			return fmt.Errorf("environment variable %s is not defined", key)
		}
	}
	node, script := os.Args[1], os.Args[2]
	data, err := os.ReadFile(filepath.Join(filepath.Dir(script), "internal", "catalog.json"))
	if err != nil {
		return err
	}
	var cat catalog
	if err := json.Unmarshal(data, &cat); err != nil {
		return err
	}

	w := &worker{node: node, script: script, idle: 5 * time.Second}
	defer w.close()

	server := mcp.NewServer(&cat.Server, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
		PageSize:     len(cat.Tools),
	})
	include := tags(os.Getenv("DOKPLOY_ENABLED_TAGS"))
	if len(include) == 0 {
		preset := strings.ToLower(strings.TrimSpace(os.Getenv("DOKPLOY_TOOL_PRESET")))
		include = tags(cat.Presets[preset]) // Unknown or unset means all.
	}
	exclude := tags(os.Getenv("DOKPLOY_DISABLED_TAGS"))
	for i := range cat.Tools {
		t := &cat.Tools[i]
		tag := strings.ToLower(t.Tag)
		if (len(include) == 0 || include[tag]) && !exclude[tag] {
			t.InputSchema = t.Schema
			server.AddTool(&t.Tool, w.call)
		}
	}
	return server.Run(ctx, &mcp.StdioTransport{})
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
