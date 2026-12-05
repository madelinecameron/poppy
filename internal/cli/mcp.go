package cli

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/madelinecameron/poppy/internal/mcp"
)

func runMCP(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	addr := fs.String("addr", "", "serve MCP over HTTP on this host:port instead of stdio")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, store, err := setupRead(ctx)
	if err != nil {
		return err
	}
	server := mcp.New(cfg, store)

	if *addr != "" {
		fmt.Fprintf(os.Stderr, "poppy: serving MCP on http://%s/mcp\n", *addr)
		return http.ListenAndServe(*addr, server.Handler())
	}

	// The protocol owns stdout; diagnostics must not corrupt the JSON stream,
	// so nothing here writes there. Serve returns when stdin reaches EOF, which
	// is how an MCP client signals shutdown.
	return server.Serve(ctx, os.Stdin, os.Stdout)
}
