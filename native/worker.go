package main

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A burst of parallel calls shares a single backend. Only the last release arms
// the idle timer; a slow or concurrent call must never be reaped as idle.
type worker struct {
	node, script string
	idle         time.Duration
	mu           sync.Mutex
	session      *mcp.ClientSession
	active       int
	timer        *time.Timer
}

func (w *worker) acquire(ctx context.Context) (*mcp.ClientSession, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	if w.session == nil {
		cmd := exec.Command(w.node, w.script, "--internal-worker")
		cmd.Stderr = os.Stderr
		client := mcp.NewClient(&mcp.Implementation{Name: "dokploy-idle", Version: "1"}, nil)
		start, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		session, err := client.Connect(start, &mcp.CommandTransport{Command: cmd},
			&mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
		if err != nil {
			return nil, err
		}
		w.session = session
		w.active = 0
	}
	w.active++
	return w.session, nil
}

func (w *worker) release(s *mcp.ClientSession, callErr error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.session != s {
		return
	}
	w.active--
	if errors.Is(callErr, mcp.ErrConnectionClosed) {
		w.session = nil
		s.Close()
		return
	}
	if w.active == 0 {
		var t *time.Timer
		t = time.AfterFunc(w.idle, func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.timer == t {
				w.timer, w.session = nil, nil
				s.Close()
			}
		})
		w.timer = t
	}
}

func (w *worker) call(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s, err := w.acquire(ctx)
	if err != nil {
		return nil, err
	}
	// Never retry a dispatched call: the API may already have applied it.
	meta := maps.Clone(req.Params.Meta)
	// This hop has already negotiated its own legacy session.
	delete(meta, mcp.MetaKeyProtocolVersion)
	delete(meta, mcp.MetaKeyClientInfo)
	delete(meta, mcp.MetaKeyClientCapabilities)
	params := &mcp.CallToolParams{Name: req.Params.Name, Meta: meta}
	if len(req.Params.Arguments) != 0 {
		params.Arguments = req.Params.Arguments
	}
	result, err := s.CallTool(ctx, params)
	w.release(s, err)
	return result, err
}

func (w *worker) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	if w.session != nil {
		w.session.Close()
		w.session = nil
	}
}
