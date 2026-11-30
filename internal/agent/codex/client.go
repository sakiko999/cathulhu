package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Frame models one NDJSON JSON-RPC message on codex app-server stdio.
type Frame struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("codex rpc error %d: %s", e.Code, e.Message)
}

// Client is a bidirectional NDJSON JSON-RPC client for `codex app-server`.
type Client struct {
	stdin   io.WriteCloser
	writeMu sync.Mutex

	nextID    atomic.Int64
	pendingMu sync.Mutex
	pending   map[string]chan Frame
	closed    atomic.Bool

	stderrMu  sync.Mutex
	stderrBuf []byte

	OnNotification  func(method string, params json.RawMessage)
	OnServerRequest func(id json.RawMessage, method string, params json.RawMessage)
	OnExit          func(err error)
}

const maxStderrRingBytes = 8 * 1024

func NewClient(stdin io.WriteCloser, stdout, stderr io.Reader) *Client {
	c := &Client{
		stdin:   stdin,
		pending: make(map[string]chan Frame),
	}
	if stderr != nil {
		go c.drainStderr(stderr)
	}
	go c.readLoop(stdout)
	return c
}

// Initialize performs the required initialize -> initialized handshake.
func (c *Client) Initialize(ctx context.Context, clientName, version string) error {
	if clientName == "" {
		clientName = "cathulhu"
	}
	if version == "" {
		version = "0.1.0"
	}
	_, err := c.Request(ctx, "initialize", map[string]any{
		"clientInfo": map[string]any{
			"name":    clientName,
			"title":   "Cathulhu",
			"version": version,
		},
		"capabilities": map[string]any{
			"experimentalApi": true,
		},
	})
	if err != nil {
		return fmt.Errorf("codex initialize: %w", err)
	}
	return c.Notify("initialized", map[string]any{})
}

func (c *Client) Request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if c.closed.Load() {
		return nil, errors.New("codex client closed")
	}
	idNum := c.nextID.Add(1)
	idKey := fmt.Sprintf("%d", idNum)
	idRaw := json.RawMessage(idKey)

	ch := make(chan Frame, 1)
	c.pendingMu.Lock()
	c.pending[idKey] = ch
	c.pendingMu.Unlock()
	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, idKey)
		c.pendingMu.Unlock()
	}()

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		rawParams = b
	}

	if err := c.writeFrame(Frame{ID: idRaw, Method: method, Params: rawParams}); err != nil {
		return nil, err
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			tail := c.StderrTail()
			if tail != "" {
				return nil, fmt.Errorf("codex app-server closed: %s", tail)
			}
			return nil, errors.New("codex app-server closed")
		}
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Client) Notify(method string, params any) error {
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}
	return c.writeFrame(Frame{Method: method, Params: rawParams})
}

func (c *Client) Reply(id json.RawMessage, result any) error {
	b, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return c.writeFrame(Frame{ID: id, Result: b})
}

func (c *Client) StderrTail() string {
	c.stderrMu.Lock()
	defer c.stderrMu.Unlock()
	return strings.TrimSpace(string(c.stderrBuf))
}

func (c *Client) Close() error {
	c.closed.Store(true)
	if c.stdin != nil {
		return c.stdin.Close()
	}
	return nil
}

func (c *Client) writeFrame(f Frame) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(b)
	return err
}

func (c *Client) drainStderr(r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			c.stderrMu.Lock()
			c.stderrBuf = append(c.stderrBuf, buf[:n]...)
			if len(c.stderrBuf) > maxStderrRingBytes {
				c.stderrBuf = c.stderrBuf[len(c.stderrBuf)-maxStderrRingBytes:]
			}
			c.stderrMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// readLoop uses bufio.Reader.ReadBytes('\n') instead of bufio.Scanner so large
// diffs or tool outputs (>64KB) never crash the transport.
func (c *Client) readLoop(stdout io.Reader) {
	reader := bufio.NewReaderSize(stdout, 256*1024)
	var exitErr error
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				var f Frame
				if jErr := json.Unmarshal([]byte(trimmed), &f); jErr == nil {
					c.dispatch(f)
				}
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				exitErr = err
			}
			break
		}
	}

	c.closed.Store(true)
	c.pendingMu.Lock()
	for k, ch := range c.pending {
		close(ch)
		delete(c.pending, k)
	}
	c.pendingMu.Unlock()

	if c.OnExit != nil {
		c.OnExit(exitErr)
	}
}

func (c *Client) dispatch(f Frame) {
	hasID := len(f.ID) > 0 && string(f.ID) != "null"
	switch {
	case f.Method == "" && hasID:
		key := strings.Trim(string(f.ID), `"`)
		c.pendingMu.Lock()
		ch := c.pending[key]
		c.pendingMu.Unlock()
		if ch != nil {
			ch <- f
		}
	case f.Method != "" && hasID:
		// Server-to-client request (e.g. approval): run off readLoop to avoid blocking.
		if c.OnServerRequest != nil {
			go c.OnServerRequest(f.ID, f.Method, f.Params)
		}
	case f.Method != "":
		if c.OnNotification != nil {
			c.OnNotification(f.Method, f.Params)
		}
	}
}

// DeltaCoalescer batches rapid token deltas per item to ~30fps so MyGo UI redraws stay smooth.
type DeltaCoalescer struct {
	mu       sync.Mutex
	turnID   string
	itemID   string
	buf      strings.Builder
	interval time.Duration
	onFlush  func(turnID, itemID, delta string)
	stopCh   chan struct{}
	once     sync.Once
}

func NewDeltaCoalescer(interval time.Duration, onFlush func(turnID, itemID, delta string)) *DeltaCoalescer {
	if interval <= 0 {
		interval = 33 * time.Millisecond
	}
	d := &DeltaCoalescer{
		interval: interval,
		onFlush:  onFlush,
		stopCh:   make(chan struct{}),
	}
	go d.loop()
	return d
}

func (d *DeltaCoalescer) Push(turnID, itemID, delta string) {
	d.mu.Lock()
	if d.buf.Len() > 0 && (d.turnID != turnID || d.itemID != itemID) {
		prevTurn, prevItem, prevText := d.turnID, d.itemID, d.buf.String()
		d.buf.Reset()
		d.turnID, d.itemID = turnID, itemID
		d.buf.WriteString(delta)
		d.mu.Unlock()
		d.onFlush(prevTurn, prevItem, prevText)
		return
	}
	d.turnID, d.itemID = turnID, itemID
	d.buf.WriteString(delta)
	if d.buf.Len() >= 64*1024 {
		t, it, txt := d.turnID, d.itemID, d.buf.String()
		d.buf.Reset()
		d.mu.Unlock()
		d.onFlush(t, it, txt)
		return
	}
	d.mu.Unlock()
}

func (d *DeltaCoalescer) Flush() {
	d.mu.Lock()
	if d.buf.Len() == 0 {
		d.mu.Unlock()
		return
	}
	t, it, txt := d.turnID, d.itemID, d.buf.String()
	d.buf.Reset()
	d.mu.Unlock()
	d.onFlush(t, it, txt)
}

func (d *DeltaCoalescer) Close() {
	d.once.Do(func() {
		close(d.stopCh)
		d.Flush()
	})
}

func (d *DeltaCoalescer) loop() {
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			d.Flush()
		case <-d.stopCh:
			return
		}
	}
}
