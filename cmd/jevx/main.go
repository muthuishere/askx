// Command jevx is the JevX judgement CLI, now maintained inside askx (also reachable as "askx jev").
package main

import (
	"os"

	jev "github.com/muthuishere/askx/internal/jev/cli"
)

var version = "dev"

func main() {
	jev.Version = version
	jev.Main(os.Args)
}
