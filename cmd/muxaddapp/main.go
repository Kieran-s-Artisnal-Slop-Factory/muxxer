// muxaddapp helps you write an entry for apps.json, and prints the git commands
// that go with it.
//
// It does not touch apps.json. That file is hand-edited, it is parsed with
// DisallowUnknownFields so a stray key is a startup error, and it is the single
// declaration of what this gateway serves — a tool that rewrote it in place
// would have to preserve the operator's formatting, would need a backup story,
// and would turn "what changed?" into a question about a program instead of a
// diff. Printing a block to paste keeps the person in the loop at the moment
// they should be.
//
// It does not run git either. It prints the commands, because cloning into
// somebody's repository on a button press is not a thing a form should do, and
// one line of shell is something they can read first.
//
// Usage:
//
//	muxaddapp              # question-at-a-time on the terminal
//	muxaddapp --web        # the same form in a browser, on localhost
//	muxaddapp --web --addr 127.0.0.1:9000
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	var (
		web  = flag.Bool("web", false, "serve the form in a browser instead of asking on the terminal")
		addr = flag.String("addr", "127.0.0.1:8099", "address for --web; loopback by default, because this is a tool not a service")
	)
	flag.Parse()

	var err error
	if *web {
		err = serveWeb(*addr)
	} else {
		err = runCLI(os.Stdin, os.Stdout)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "\nmuxaddapp: %v\n", err)
		os.Exit(1)
	}
}
