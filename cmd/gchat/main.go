package main

import (
	"os"

	"github.com/deadpool-cant-die/gchat/internal/app"
)

func main() { os.Exit(app.Run(os.Args[1:])) }
