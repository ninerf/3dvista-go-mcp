package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ninerf/3dvista-go-mcp/internal/server"
)

const version = "1.0.0"

func main() {
	// Strict MCP stdio hygiene: NEVER write logs or diagnostics to stdout.
	log.SetOutput(os.Stderr)
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	showVersion := flag.Bool("version", false, "Print server version and exit")
	installDir := flag.String("install-dir", os.Getenv("TDV_INSTALL_DIR"), "Override 3DVista Virtual Tour Pro installation directory")
	flag.Parse()

	if *showVersion {
		fmt.Fprintf(os.Stderr, "3dvista-go-mcp v%s\n", version)
		os.Exit(0)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv, app := server.New(*installDir)
	defer app.Shutdown()

	if err := srv.Run(ctx, &mcp.StdioTransport{}); err != nil {
		if ctx.Err() == nil {
			log.Printf("3dvista-go-mcp terminated with error: %v", err)
			os.Exit(1)
		}
	}
}
