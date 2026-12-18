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
	if len(os.Args) > 1 {
		if e == nil {
			if known, e := bridge.Command(a, os.Args[1:], os.Stdout); known {
				if e != nil {
					fmt.Fprintln(os.Stderr, "gchat-mcp:", e)
					os.Exit(1)
				}
				return
			}
		}
		os.Exit(app.Run(os.Args[1:])) // The cli tool runs this binary again as the gchat command.
	}
	if e != nil || bridge.Run(context.Background(), a, &mcp.StdioTransport{}) != nil {
		fmt.Fprintln(os.Stderr, "gchat-mcp: check configuration and transport")
		os.Exit(1)
	}
}
