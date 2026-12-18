package main

import (
	"os"

	"github.com/justn-hyeok/gchat/internal/app"
)

func main() { os.Exit(app.Run(os.Args[1:])) }
