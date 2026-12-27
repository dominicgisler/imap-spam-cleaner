package imap

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dominicgisler/imap-spam-cleaner/app"
)

// A connection can also die without being closed (e.g. a dropped NAT entry), the
// check must not wait for an answer forever.
func TestEnsureConnectedSilentServer(t *testing.T) {
	defer func(d time.Duration) { noopTimeout = d }(noopTimeout)
	noopTimeout = 50 * time.Millisecond

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	var conns atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			// only the first connection ignores NOOP
			go serve(conn, conns.Add(1) == 1)
		}
	}()

	i, err := New(app.Inbox{
		Host:     "127.0.0.1",
		Port:     ln.Addr().(*net.TCPAddr).Port,
		Username: "info@example.com",
		Password: "secret",
		Inbox:    "INBOX",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close()
	if _, err = i.LoadMessages(); err != nil {
		t.Fatal(err)
	}

	if err = i.EnsureConnected(); err != nil {
		t.Fatal(err)
	}
	if got := conns.Load(); got != 2 {
		t.Fatalf("opened %d connections, want 2", got)
	}
}

// serve answers IMAP commands for an empty mailbox.
func serve(conn net.Conn, ignoreNoop bool) {
	defer func() { _ = conn.Close() }()
	_, _ = fmt.Fprint(conn, "* OK [CAPABILITY IMAP4rev1] ready\r\n")
	sc := bufio.NewScanner(conn)
	for sc.Scan() {
		tag, cmd, _ := strings.Cut(sc.Text(), " ")
		switch {
		case strings.HasPrefix(cmd, "NOOP") && ignoreNoop:
			continue
		case strings.HasPrefix(cmd, "SELECT"):
			_, _ = fmt.Fprint(conn, "* 0 EXISTS\r\n* FLAGS ()\r\n* OK [UIDVALIDITY 1] ok\r\n")
		case strings.HasPrefix(cmd, "UID SEARCH"):
			_, _ = fmt.Fprint(conn, "* SEARCH\r\n")
		}
		_, _ = fmt.Fprintf(conn, "%s OK done\r\n", tag)
	}
}
