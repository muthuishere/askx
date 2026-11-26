package main

import (
	"os"

	"github.com/muthuishere/askx/internal/askx"
)

func main() {
	piped := false
	if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice == 0 {
		piped = true
	}
	os.Exit(askx.Main(os.Args[1:], askx.IO{Stdin: os.Stdin, StdinPiped: piped, Stdout: os.Stdout, Stderr: os.Stderr}))
}
