//go:build linux

package v1

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

const MCPPath = "/mcp"
const MCPProtocol = "hhub-mcp-stdio"

// OpenMCP upgrades a generation-authenticated connection to an MCP stdio stream.
func OpenMCP(ctx context.Context, socket, token, key, envelope string) (io.ReadWriteCloser, error) {
	if key == "" || len(key) > 128 {
		return nil, errors.New("missing MCP session key")
	}
	conn, err := DialWorker(ctx, socket, token)
	if err != nil {
		return nil, fmt.Errorf("open MCP worker: %w", err)
	}
	stream, err := upgradeMCP(ctx, conn, token, key, envelope)
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return stream, nil
}

func upgradeMCP(ctx context.Context, conn net.Conn, token, key, envelope string) (*mcpStream, error) {
	at, bounded := ctx.Deadline()
	if !bounded {
		at = time.Now().Add(time.Minute)
	}
	if err := conn.SetDeadline(at); err != nil {
		return nil, fmt.Errorf("bound MCP stream: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+Loopback+MCPPath, nil)
	if err != nil {
		return nil, fmt.Errorf("build MCP handshake: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set(WorkerCredentialHeader, envelope)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", MCPProtocol)
	if err := req.Write(conn); err != nil {
		return nil, fmt.Errorf("send MCP handshake: %w", err)
	}
	reader := bufio.NewReader(conn)
	res, err := http.ReadResponse(reader, req)
	if err != nil {
		return nil, fmt.Errorf("read MCP handshake: %w", err)
	}
	if res.StatusCode != http.StatusSwitchingProtocols || res.Header.Get("Upgrade") != MCPProtocol {
		return nil, fmt.Errorf("worker refused MCP stream: HTTP %d", res.StatusCode)
	}
	return &mcpStream{Conn: conn, reader: reader}, nil
}

type mcpStream struct {
	net.Conn
	reader *bufio.Reader
}

func (s *mcpStream) Read(p []byte) (int, error) {
	n, err := s.reader.Read(p)
	return n, err //nolint:wrapcheck // preserve stream EOF and connection errors
}
