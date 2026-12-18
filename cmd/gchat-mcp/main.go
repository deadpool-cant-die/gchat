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
	a, e := app.Open()
	if e != nil || bridge.Run(context.Background(), a, &mcp.StdioTransport{}) != nil {
		fmt.Fprintln(os.Stderr, "gchat-mcp: check configuration and transport")
		os.Exit(1)
	}
}
