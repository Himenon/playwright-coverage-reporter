package cdp

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/merger"
)

// Target represents a single entry from Node.js / Chromium /json inspector discovery.
type Target struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// Client is a lightweight pure-Go Chrome DevTools Protocol client over RFC 6455 WebSocket.
type Client struct {
	conn      net.Conn
	br        *bufio.Reader
	writeMu   sync.Mutex
	pendingMu sync.Mutex
	pending   map[int64]chan rpcResponse
	nextID    atomic.Int64
	closed    atomic.Bool
	done      chan struct{}
}

type rpcRequest struct {
	ID     int64  `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type rpcResponse struct {
	ID     int64           `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// DiscoverTargets fetches the /json target list from a CDP endpoint (e.g. 127.0.0.1:9230).
func DiscoverTargets(ctx context.Context, host string, port int) ([]Target, error) {
	if host == "" {
		host = "127.0.0.1"
	}
	endpoint := fmt.Sprintf("http://%s:%d/json", host, port)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cdp discovery %s returned status %d", endpoint, resp.StatusCode)
	}
	var targets []Target
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return nil, err
	}
	return targets, nil
}

// Connect discovers the first inspectable Node/page target on host:port and establishes a CDP WebSocket session.
func Connect(ctx context.Context, host string, port int) (*Client, error) {
	targets, err := DiscoverTargets(ctx, host, port)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if t.WebSocketDebuggerURL != "" {
			return DialWebSocket(ctx, t.WebSocketDebuggerURL)
		}
	}
	return nil, fmt.Errorf("no inspectable CDP target found on %s:%d", host, port)
}

// DialWebSocket opens a direct RFC 6455 WebSocket connection to a ws:// CDP URL.
func DialWebSocket(ctx context.Context, wsURL string) (*Client, error) {
	u, err := url.Parse(wsURL)
	if err != nil {
		return nil, err
	}
	addr := u.Host
	if !strings.Contains(addr, ":") {
		addr += ":80"
	}

	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}

	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		conn.Close()
		return nil, err
	}
	wsKey := base64.StdEncoding.EncodeToString(keyBytes)

	reqPath := u.RequestURI()
	if reqPath == "" {
		reqPath = "/"
	}
	handshake := fmt.Sprintf(
		"GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		reqPath, u.Host, wsKey,
	)
	if _, err := conn.Write([]byte(handshake)); err != nil {
		conn.Close()
		return nil, err
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		conn.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		conn.Close()
		return nil, fmt.Errorf("websocket upgrade failed: status %d", resp.StatusCode)
	}
	expectedAccept := computeWebSocketAccept(wsKey)
	if resp.Header.Get("Sec-WebSocket-Accept") != expectedAccept {
		conn.Close()
		return nil, errors.New("websocket Sec-WebSocket-Accept mismatch")
	}

	return NewClientFromConn(conn, br), nil
}

// NewClientFromConn wraps an already-upgraded WebSocket net.Conn (useful for tests and custom transports).
func NewClientFromConn(conn net.Conn, br *bufio.Reader) *Client {
	if br == nil {
		br = bufio.NewReader(conn)
	}
	c := &Client{
		conn:    conn,
		br:      br,
		pending: make(map[int64]chan rpcResponse),
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c
}

func computeWebSocketAccept(key string) string {
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(h[:])
}

// Close closes the underlying WebSocket connection.
func (c *Client) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	return c.conn.Close()
}

// Call invokes a CDP method and awaits its matching response.
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan rpcResponse, 1)

	c.pendingMu.Lock()
	if c.closed.Load() {
		c.pendingMu.Unlock()
		return nil, errors.New("cdp client closed")
	}
	c.pending[id] = ch
	c.pendingMu.Unlock()

	payload, err := json.Marshal(rpcRequest{ID: id, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	if err := c.writeTextFrame(payload); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, err
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, errors.New("cdp connection closed while waiting for response")
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("cdp error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, ctx.Err()
	case <-c.done:
		return nil, errors.New("cdp connection closed")
	}
}

// StartPreciseCoverage enables the V8 Profiler domain and starts detailed call-count coverage.
func (c *Client) StartPreciseCoverage(ctx context.Context) error {
	if _, err := c.Call(ctx, "Profiler.enable", nil); err != nil {
		return err
	}
	_, err := c.Call(ctx, "Profiler.startPreciseCoverage", map[string]any{
		"callCount": true,
		"detailed":  true,
	})
	return err
}

// TakePreciseCoverage collects delta V8 ScriptCoverage since the previous call.
func (c *Client) TakePreciseCoverage(ctx context.Context) ([]merger.V8ScriptCoverage, error) {
	raw, err := c.Call(ctx, "Profiler.takePreciseCoverage", nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Result []merger.V8ScriptCoverage `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Result, nil
}

// GetProcessPID queries `process.pid` from the remote Node.js inspector target for PID deduplication.
func (c *Client) GetProcessPID(ctx context.Context) (int, error) {
	raw, err := c.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    "process.pid",
		"returnByValue": true,
	})
	if err != nil {
		return 0, err
	}
	var out struct {
		Result struct {
			Value float64 `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, err
	}
	return int(out.Result.Value), nil
}

func (c *Client) writeTextFrame(payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	var header []byte
	header = append(header, 0x81) // FIN + text frame
	n := len(payload)
	switch {
	case n < 126:
		header = append(header, byte(0x80|n)) // Masked bit set (client -> server required by RFC 6455)
	case n <= 65535:
		header = append(header, 0x80|126, byte(n>>8), byte(n))
	default:
		var lenBuf [8]byte
		binary.BigEndian.PutUint64(lenBuf[:], uint64(n))
		header = append(header, 0x80|127)
		header = append(header, lenBuf[:]...)
	}

	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	header = append(header, mask[:]...)

	masked := make([]byte, n)
	for i := 0; i < n; i++ {
		masked[i] = payload[i] ^ mask[i%4]
	}

	if _, err := c.conn.Write(header); err != nil {
		return err
	}
	_, err := c.conn.Write(masked)
	return err
}

func (c *Client) readLoop() {
	defer func() {
		c.closed.Store(true)
		close(c.done)
		c.pendingMu.Lock()
		for id, ch := range c.pending {
			close(ch)
			delete(c.pending, id)
		}
		c.pendingMu.Unlock()
	}()

	for {
		opcode, payload, err := c.readFrame()
		if err != nil {
			return
		}
		switch opcode {
		case 0x8: // Close
			return
		case 0x9: // Ping -> Pong
			_ = c.writeControlFrame(0xA, payload)
		case 0x1, 0x2: // Text / Binary
			var resp rpcResponse
			if err := json.Unmarshal(payload, &resp); err == nil && resp.ID > 0 {
				c.pendingMu.Lock()
				ch, ok := c.pending[resp.ID]
				if ok {
					delete(c.pending, resp.ID)
				}
				c.pendingMu.Unlock()
				if ok {
					ch <- resp
					close(ch)
				}
			}
		}
	}
}

func (c *Client) writeControlFrame(opcode byte, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if len(payload) > 125 {
		payload = payload[:125]
	}
	var mask [4]byte
	_, _ = rand.Read(mask[:])
	buf := make([]byte, 0, 6+len(payload))
	buf = append(buf, 0x80|opcode, 0x80|byte(len(payload)))
	buf = append(buf, mask[:]...)
	for i := range payload {
		buf = append(buf, payload[i]^mask[i%4])
	}
	_, err := c.conn.Write(buf)
	return err
}

func (c *Client) readFrame() (byte, []byte, error) {
	var msg []byte
	var firstOpcode byte

	for {
		var hdr [2]byte
		if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
			return 0, nil, err
		}
		fin := (hdr[0] & 0x80) != 0
		opcode := hdr[0] & 0x0F
		if firstOpcode == 0 && opcode != 0 {
			firstOpcode = opcode
		}
		masked := (hdr[1] & 0x80) != 0
		length := uint64(hdr[1] & 0x7F)
		switch length {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(c.br, ext[:]); err != nil {
				return 0, nil, err
			}
			length = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(c.br, ext[:]); err != nil {
				return 0, nil, err
			}
			length = binary.BigEndian.Uint64(ext[:])
		}

		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(c.br, mask[:]); err != nil {
				return 0, nil, err
			}
		}

		chunk := make([]byte, length)
		if _, err := io.ReadFull(c.br, chunk); err != nil {
			return 0, nil, err
		}
		if masked {
			for i := range chunk {
				chunk[i] ^= mask[i%4]
			}
		}
		msg = append(msg, chunk...)
		if fin {
			return firstOpcode, msg, nil
		}
	}
}
