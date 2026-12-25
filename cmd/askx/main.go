package main

import (
	"os"

	"golang.org/x/term"

	"github.com/muthuishere/askx/internal/askx"
)

func main() {
	piped := false
	if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice == 0 {
		piped = true
	}
	// a person is there to answer an approval only when both stdin and stderr are a terminal
	terminal := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
	self, _ := os.Executable()
	os.Exit(askx.Main(os.Args[1:], askx.IO{Self: self, Stdin: os.Stdin, StdinPiped: piped, Terminal: terminal, Stdout: os.Stdout, Stderr: os.Stderr}))
}
