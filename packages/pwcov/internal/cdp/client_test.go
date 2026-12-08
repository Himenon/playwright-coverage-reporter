package cdp

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

func TestCDPClientStartTakeCoverageAndPID(t *testing.T) {
	// Use net.Pipe() for an in-memory, deterministic RFC 6455 CDP WebSocket server test.
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	go func() {
		br := bufio.NewReader(serverConn)
		for {
			payload, err := readServerWSFrame(br)
			if err != nil {
				return
			}
			var req rpcRequest
			if err := json.Unmarshal(payload, &req); err != nil {
				return
			}
			var res any
			switch req.Method {
			case "Profiler.enable", "Profiler.startPreciseCoverage":
				res = map[string]any{}
			case "Runtime.evaluate":
				res = map[string]any{"result": map[string]any{"type": "number", "value": 4242}}
			case "Profiler.takePreciseCoverage":
				res = map[string]any{
					"result": []map[string]any{{
						"scriptId": "10",
						"url":      "file:///repo/apps/web/.next/server/app/page.js",
						"functions": []map[string]any{{
							"functionName":    "Page",
							"isBlockCoverage": true,
							"ranges":          []map[string]any{{"startOffset": 0, "endOffset": 40, "count": 3}},
						}},
					}},
				}
			}
			respBytes, _ := json.Marshal(map[string]any{"id": req.ID, "result": res})
			_ = writeServerWSFrame(serverConn, respBytes)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client := NewClientFromConn(clientConn, nil)
	defer client.Close()

	if err := client.StartPreciseCoverage(ctx); err != nil {
		t.Fatalf("StartPreciseCoverage failed: %v", err)
	}

	pid, err := client.GetProcessPID(ctx)
	if err != nil || pid != 4242 {
		t.Fatalf("expected PID 4242, got (%d, %v)", pid, err)
	}

	cov, err := client.TakePreciseCoverage(ctx)
	if err != nil {
		t.Fatalf("TakePreciseCoverage failed: %v", err)
	}
	if len(cov) != 1 || cov[0].URL != "file:///repo/apps/web/.next/server/app/page.js" {
		t.Fatalf("unexpected coverage result: %+v", cov)
	}
}

func TestComputeWebSocketAcceptRFC6455(t *testing.T) {
	// Official RFC 6455 Section 1.3 test vector.
	got := computeWebSocketAccept("dGhlIHNhbXBsZSBub25jZQ==")
	want := "s3pPLMBiTxaQ9kYGzzhZRbK+xOo="
	if got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
}

func readServerWSFrame(br *bufio.Reader) ([]byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil {
		return nil, err
	}
	length := uint64(hdr[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(br, ext[:]); err != nil {
			return nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(br, ext[:]); err != nil {
			return nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	var mask [4]byte
	if (hdr[1] & 0x80) != 0 {
		if _, err := io.ReadFull(br, mask[:]); err != nil {
			return nil, err
		}
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(br, buf); err != nil {
		return nil, err
	}
	if (hdr[1] & 0x80) != 0 {
		for i := range buf {
			buf[i] ^= mask[i%4]
		}
	}
	return buf, nil
}

func writeServerWSFrame(w io.Writer, payload []byte) error {
	var hdr []byte
	hdr = append(hdr, 0x81)
	n := len(payload)
	if n < 126 {
		hdr = append(hdr, byte(n))
	} else if n <= 65535 {
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	} else {
		return fmt.Errorf("payload too large for mock frame")
	}
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}
