// Package ipc implements the V1 NDJSON / JSON-RPC 2.0 transport used between
// harness-ui and harnessd.
package ipc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"kine/internal/security"
	"kine/internal/store"
)

// MaxLine is the largest accepted NDJSON line (1 MiB per SPEC section 8).
const MaxLine = 1024 * 1024

type handler func(context.Context, json.RawMessage) (any, error)

// Dispatcher receives channel events that need orchestration.
type Dispatcher interface {
	HandleUserMessage(ctx context.Context, msg *store.Message) error
	ContinueChain(ctx context.Context, channelID, messageID string) error
	ReloadBots(ctx context.Context) error
}

// TriggerReloader refreshes the live trigger watcher after CRUD.
type TriggerReloader interface {
	Reload(ctx context.Context) error
}

// Server accepts NDJSON clients and dispatches JSON-RPC methods to store.
type Server struct {
	home       string
	store      *store.Store
	gate       *security.ApprovalGate
	cancels    *CancelRegistry
	dispatcher Dispatcher
	triggers   TriggerReloader
	startedAt  time.Time

	mu      sync.Mutex
	ln      net.Listener
	clients map[*client]struct{}
	closed  bool
	wg      sync.WaitGroup
}

// NewServer creates a server. Call Serve to start listening.
func NewServer(home string, st *store.Store, gate *security.ApprovalGate) *Server {
	if gate == nil {
		gate = security.NewApprovalGate()
	}
	return &Server{
		home:      home,
		store:     st,
		gate:      gate,
		cancels:   NewCancelRegistry(),
		clients:   make(map[*client]struct{}),
		startedAt: time.Now(),
	}
}

// Gate exposes the approval gate (used by the tool loop in later waves).
func (s *Server) Gate() *security.ApprovalGate { return s.gate }

// Cancels exposes the tool cancellation registry.
func (s *Server) Cancels() *CancelRegistry { return s.cancels }

// SetDispatcher wires the multi-bot orchestrator.
func (s *Server) SetDispatcher(d Dispatcher) { s.dispatcher = d }

// SetTriggerReloader wires the live trigger manager.
func (s *Server) SetTriggerReloader(t TriggerReloader) { s.triggers = t }

// Serve listens until ctx is cancelled or a fatal error occurs.
func (s *Server) Serve(ctx context.Context) error {
	ln, err := listenSocket(s.home)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close()
		return nil
	}
	s.ln = ln
	s.mu.Unlock()

	go func() {
		<-ctx.Done()
		_ = s.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.isClosed() {
				return nil
			}
			return fmt.Errorf("ipc: accept: %w", err)
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return nil
		}
		c := newClient(s, conn)
		s.clients[c] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			c.serve()
			s.removeClient(c)
		}()
	}
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *Server) removeClient(c *client) {
	s.mu.Lock()
	delete(s.clients, c)
	s.mu.Unlock()
	c.close()
}

// Close stops accepting, disconnects every client and waits for their loops.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln := s.ln
	clients := make([]*client, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range clients {
		c.close()
	}
	s.wg.Wait()
	return nil
}

// Broadcast sends a JSON-RPC notification to every connected client.
func (s *Server) Broadcast(method string, params any) int {
	line, err := json.Marshal(struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{JSONRPC: "2.0", Method: method, Params: params})
	if err != nil {
		return 0
	}
	s.mu.Lock()
	clients := make([]*client, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.mu.Unlock()
	n := 0
	for _, c := range clients {
		if c.send(line) {
			n++
		}
	}
	return n
}

type client struct {
	srv  *Server
	conn net.Conn
	out  chan []byte
	done chan struct{}
	once sync.Once
}

func newClient(srv *Server, conn net.Conn) *client {
	c := &client{srv: srv, conn: conn, out: make(chan []byte, 256), done: make(chan struct{})}
	go c.writeLoop()
	return c
}

func (c *client) close() {
	c.once.Do(func() {
		close(c.done)
		_ = c.conn.Close()
	})
}

// send queues a complete JSON line (newline added by the writer).
func (c *client) send(payload []byte) bool {
	line := append([]byte(nil), payload...)
	select {
	case c.out <- line:
		return true
	case <-c.done:
		return false
	}
}

func (c *client) writeLoop() {
	w := bufio.NewWriterSize(c.conn, 64*1024)
	defer func() {
		_ = w.Flush()
		c.close()
	}()
	for {
		select {
		case line := <-c.out:
			if _, err := w.Write(line); err != nil {
				return
			}
			if err := w.WriteByte('\n'); err != nil {
				return
			}
			if err := w.Flush(); err != nil {
				return
			}
		case <-c.done:
			return
		}
	}
}

func (c *client) serve() {
	defer c.close()
	r := bufio.NewReaderSize(c.conn, 64*1024)
	for {
		line, err := readLine(r, MaxLine)
		if err != nil {
			if errors.Is(err, errLineTooLong) {
				c.send([]byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"line too long"}}`))
			}
			return
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if response := c.srv.handle(context.Background(), line); response != nil {
			if !c.send(response) {
				return
			}
		}
	}
}

var errLineTooLong = errors.New("ipc: line too long")

// readLine reads one newline-terminated line, rejecting lines over max bytes.
func readLine(r *bufio.Reader, max int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		line = append(line, chunk...)
		if err == bufio.ErrBufferFull {
			if len(line) > max {
				return nil, errLineTooLong
			}
			continue
		}
		if err != nil {
			if len(line) == 0 {
				return nil, err
			}
			return bytes.TrimRight(line, "\r\n"), nil
		}
		if len(line) > max {
			return nil, errLineTooLong
		}
		return bytes.TrimRight(line, "\r\n"), nil
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func errorResponse(id json.RawMessage, code int, msg string) []byte {
	b, _ := json.Marshal(rpcResponse{
		JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg},
	})
	return b
}

func (s *Server) handle(ctx context.Context, line []byte) []byte {
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return errorResponse(nil, -32700, "parse error")
	}
	if req.JSONRPC != "2.0" {
		return errorResponse(req.ID, -32600, "invalid request: jsonrpc must be 2.0")
	}
	if req.Method == "" {
		return errorResponse(req.ID, -32600, "invalid request: missing method")
	}
	notification := len(req.ID) == 0 || string(req.ID) == "null"
	h, ok := s.method(req.Method)
	if !ok {
		if notification {
			return nil
		}
		return errorResponse(req.ID, -32601, "method not found: "+req.Method)
	}
	params := req.Params
	if len(params) == 0 {
		params = json.RawMessage(`{}`)
	}
	result, err := h(ctx, params)
	if notification {
		return nil
	}
	if err != nil {
		return errorResponse(req.ID, -32603, err.Error())
	}
	b, err := json.Marshal(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
	if err != nil {
		return errorResponse(req.ID, -32603, "marshal result: "+err.Error())
	}
	return b
}

func (s *Server) method(name string) (handler, bool) {
	switch name {
	case "daemon.ping":
		return s.daemonPing, true
	case "daemon.status":
		return s.daemonStatus, true
	case "channel.list":
		return s.channelList, true
	case "channel.get":
		return s.channelGet, true
	case "channel.create":
		return s.channelCreate, true
	case "channel.history":
		return s.channelHistory, true
	case "channel.send_message":
		return s.channelSendMessage, true
	case "channel.continue_chain":
		return s.channelContinueChain, true
	case "channel.set_trust_override":
		return s.channelSetTrustOverride, true
	case "bot.list":
		return s.botList, true
	case "bot.reload":
		return s.botReload, true
	case "tool.approve":
		return s.toolApprove, true
	case "tool.cancel":
		return s.toolCancel, true
	case "trigger.list":
		return s.triggerList, true
	case "trigger.create":
		return s.triggerCreate, true
	case "trigger.delete":
		return s.triggerDelete, true
	default:
		return nil, false
	}
}

func decodeParams(raw json.RawMessage, dst any) error {
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("invalid params: %w", err)
	}
	return nil
}

func okResult() any { return map[string]any{"ok": true} }
