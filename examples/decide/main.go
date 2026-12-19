// Decide first, then act: ask whether a log shows a failure, and only when the answer is yes ask a
// model to explain it. A no and an unsure are answers, not errors, so the program reads
// Result.ExitCode. Approvals the model raises are answered by the program, which approves nothing.
//
//	go run ./examples/decide ci.log
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/muthuishere/askx"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: decide FILE")
	}
	logFile := os.Args[1]
	ctx := context.Background()

	// One client holds the config, the budget and the policy for every call that follows.
	c, err := askx.New(
		askx.Budget(200_000),
		askx.Approve("ask"),
		askx.OnApproval(func(p askx.PendingRequest) (bool, string) {
			fmt.Fprintf(os.Stderr, "declined: %s\n", p.Prompt)
			return false, "this program approves nothing"
		}),
	)
	if err != nil {
		log.Fatal(err)
	}

	res, err := c.Decide(ctx, "does this log show a failure?", askx.File(logFile))
	if err != nil {
		log.Fatal(err)
	}
	switch res.ExitCode {
	case askx.ExitNo:
		fmt.Println("no failure")
		return
	case askx.ExitUnsure:
		fmt.Println("not sure: read the log yourself")
		return
	}

	res, err = c.Ask(ctx, "Explain the failure in two sentences.", askx.File(logFile))
	switch {
	case errors.Is(err, askx.ErrIncomplete):
		log.Fatalf("the budget ran out: %v", err)
	case errors.Is(err, askx.ErrDenied):
		log.Fatalf("policy denied a tool call: %v", err)
	case err != nil:
		log.Fatal(err)
	}
	fmt.Println(res.Answer)
	fmt.Fprintf(os.Stderr, "%d tokens, run %s\n", res.Usage.Total, res.RunID)
}
