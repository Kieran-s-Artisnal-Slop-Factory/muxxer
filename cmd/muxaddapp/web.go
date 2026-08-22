// The --web interface: the same questions as the CLI, in a browser.
//
// The page and the render endpoint live in internal/addapp, because the gateway
// serves the same form from its Tools menu; this file is only the standalone
// mounting of them. The server holds no state, writes nothing and runs no git
// command — see the package comment over there for why.
//
// It binds loopback by default. This prints shell commands and reads nothing,
// so it is not dangerous — but it is a tool, not a service, and a tool that
// listens on every interface by default is a habit worth not forming.
package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"muxxerr/internal/addapp"
)

func serveWeb(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	fmt.Fprintf(os.Stderr, "\nmuxaddapp — open http://%s\n\n"+
		"Nothing is written and no git command is run. Ctrl-C when you are done.\n\n", ln.Addr())

	srv := &http.Server{
		Handler: addapp.Handler(),
		// A form on localhost, but the timeouts are here because a server
		// without them is a habit, not because anyone is attacking this.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
	}
	return srv.Serve(ln)
}
