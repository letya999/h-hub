//go:build linux

package mcpworker

import (
	"context"
	"fmt"
	"io"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Worker opens stdio only through the claimed generation's private socket.
type Worker struct {
	Slot  int
	Token string
	Key   string
}

func (w Worker) Connect(ctx context.Context) (mcp.Connection, error) {
	stream, err := wv1.OpenMCP(ctx, wv1.SocketPath(w.Slot), w.Token, w.Key)
	if err != nil {
		return nil, fmt.Errorf("connect to claimed MCP generation: %w", err)
	}
	transport := &mcp.IOTransport{Reader: io.NopCloser(stream), Writer: stream, MaxLineLength: wv1.MaxBody}
	return transport.Connect(ctx) //nolint:wrapcheck // SDK connection implements the transport contract
}
