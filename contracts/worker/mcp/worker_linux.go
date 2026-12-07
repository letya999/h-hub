//go:build linux

package mcptools

import (
	"context"
	"fmt"
	"io"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A tools/list frame also carries descriptions and output schemas.
const maxWorkerMCPFrame = 256 << 10

// Worker opens stdio only through the claimed generation's private socket.
type Worker struct {
	Slot          int
	Token         string
	Key, Envelope string
}

func (w Worker) Connect(ctx context.Context) (mcp.Connection, error) {
	stream, err := wv1.OpenMCP(ctx, wv1.SocketPath(w.Slot), w.Token, w.Key, w.Envelope)
	if err != nil {
		return nil, fmt.Errorf("connect to claimed MCP generation: %w", err)
	}
	transport := &mcp.IOTransport{Reader: io.NopCloser(stream), Writer: stream, MaxLineLength: maxWorkerMCPFrame}
	wrappedValue, operationErr := transport.Connect(ctx)
	return wrappedValue, herrors.Context("connect", operationErr)
}
