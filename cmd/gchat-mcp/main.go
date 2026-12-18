package main

import (
	"context"
	"fmt"
	"os"

	"github.com/justn-hyeok/gchat/internal/app"
	"github.com/justn-hyeok/gchat/internal/bridge"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if len(os.Args) > 1 { // The cli tool runs this binary again as the gchat command.
		os.Exit(app.Run(os.Args[1:]))
	}
	a, e := app.Open()
	if e != nil || bridge.Run(context.Background(), a, &mcp.StdioTransport{}) != nil {
		fmt.Fprintln(os.Stderr, "gchat-mcp: check configuration and transport")
		os.Exit(1)
	}
}
