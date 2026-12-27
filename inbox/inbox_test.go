package inbox

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dominicgisler/imap-spam-cleaner/app"
	"github.com/dominicgisler/imap-spam-cleaner/database"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

const (
	testUser = "info@example.com"
	testPass = "secret"
)

// imapServer is an in-memory IMAP server that can drop its connections.
type imapServer struct {
	net.Listener
	user *imapmemserver.User

	mu    sync.Mutex
	conns []net.Conn
}

func newIMAPServer(t *testing.T, messages int) *imapServer {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &imapServer{Listener: ln, user: imapmemserver.NewUser(testUser, testPass)}
	s.createInbox(t, messages)
	if err = s.user.Create("Spam", nil); err != nil {
		t.Fatal(err)
	}

	mem := imapmemserver.New()
	mem.AddUser(s.user)
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapMove: {}, imap.CapUIDPlus: {}},
		InsecureAuth: true,
		Logger:       log.New(io.Discard, "", 0),
	})
	go func() { _ = srv.Serve(s) }()
	t.Cleanup(func() { _ = srv.Close() })

	return s
}

func (s *imapServer) Accept() (net.Conn, error) {
	conn, err := s.Listener.Accept()
	if err == nil {
		s.mu.Lock()
		s.conns = append(s.conns, conn)
		s.mu.Unlock()
	}
	return conn, err
}

func (s *imapServer) dropConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, conn := range s.conns {
		_ = conn.Close()
	}
}

func (s *imapServer) connectionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

func (s *imapServer) createInbox(t *testing.T, messages int) {
	t.Helper()
	if err := s.user.Create("INBOX", nil); err != nil {
		t.Error(err)
	}
	for i := range messages {
		msg := fmt.Sprintf("From: sender@example.com\r\nSubject: message %d\r\n\r\nHello\r\n", i)
		if _, err := s.user.Append("INBOX", literal{strings.NewReader(msg)}, &imap.AppendOptions{Time: time.Now()}); err != nil {
			t.Error(err)
		}
	}
}

func (s *imapServer) status(t *testing.T, mailbox string) *imap.StatusData {
	t.Helper()
	data, err := s.user.Status(mailbox, &imap.StatusOptions{NumMessages: true, NumUnseen: true})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type literal struct {
	*strings.Reader
}

// run processes the inbox once with a fake rspamd, which calls onAnalyze with
// the index of the message and reports the messages in spam as spam.
func (s *imapServer) run(t *testing.T, spam []int, onAnalyze func(n int)) database.RunSummary {
	t.Helper()

	if err := database.Init(filepath.Join(t.TempDir(), "store.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})

	n := 0 // messages are analyzed one at a time
	rspamd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		onAnalyze(n)
		score := 0
		if slices.Contains(spam, n) {
			score = 10
		}
		n++
		_, _ = fmt.Fprintf(w, `{"score": %d, "required_score": 10}`, score)
	}))
	defer rspamd.Close()

	processInbox(app.Context{Config: &app.Config{}}, app.Inbox{
		Host:     "127.0.0.1",
		Port:     s.Addr().(*net.TCPAddr).Port,
		Username: testUser,
		Password: testPass,
		Inbox:    "INBOX",
		Spam:     "Spam",
		MinScore: 80,
		MarkRead: true,
	}, app.Provider{Type: "rspamd", Config: map[string]string{"url": rspamd.URL}})

	summaries, err := database.ListRunSummaries(testUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(summaries) != 1 {
		t.Fatalf("got %d run summaries, want 1", len(summaries))
	}
	return summaries[0]
}

// Servers may drop a connection that is idle while messages are analyzed (#107).
func TestProcessInboxReconnects(t *testing.T) {
	tests := []struct {
		name            string
		dropAt          []int
		wantConnections int
	}{
		{"connection stays open", nil, 1},
		{"dropped before the first spam", []int{0}, 2},
		{"dropped between two spam messages", []int{2}, 2},
		{"dropped during every analysis", []int{0, 1, 2, 3}, 3},
		{"dropped after the last spam", []int{3}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newIMAPServer(t, 4)
			run := srv.run(t, []int{1, 2}, func(n int) {
				if slices.Contains(tt.dropAt, n) {
					srv.dropConnections()
				}
			})

			if run.MessageCount != 4 || run.MovedCount != 2 || run.FailedCount != 0 {
				t.Errorf("run = %+v, want 4 messages, 2 moved, 0 failed", run)
			}
			if got := *srv.status(t, "INBOX").NumMessages; got != 2 {
				t.Errorf("%d messages left in inbox, want 2", got)
			}
			spam := srv.status(t, "Spam")
			if *spam.NumMessages != 2 || *spam.NumUnseen != 0 {
				t.Errorf("spam folder has %d messages, %d unread, want 2 and 0", *spam.NumMessages, *spam.NumUnseen)
			}
			if got := srv.connectionCount(); got != tt.wantConnections {
				t.Errorf("opened %d connections, want %d", got, tt.wantConnections)
			}
		})
	}
}

// The UIDs of the loaded messages point to other messages if the mailbox was
// recreated in the meantime, so nothing may be moved.
func TestProcessInboxMailboxRecreated(t *testing.T) {
	srv := newIMAPServer(t, 2)
	run := srv.run(t, []int{0, 1}, func(n int) {
		if n == 0 {
			srv.dropConnections()
			if err := srv.user.Delete("INBOX"); err != nil {
				t.Error(err)
			}
			srv.createInbox(t, 2)
		}
	})

	if run.MovedCount != 0 {
		t.Errorf("moved %d messages, want 0", run.MovedCount)
	}
	if got := *srv.status(t, "INBOX").NumMessages; got != 2 {
		t.Errorf("%d messages left in inbox, want 2", got)
	}
}

// A failed reconnect must not end the run.
func TestProcessInboxServerGone(t *testing.T) {
	srv := newIMAPServer(t, 2)
	run := srv.run(t, []int{0, 1}, func(n int) {
		if n == 0 {
			_ = srv.Close()
			srv.dropConnections()
		}
	})

	if run.MessageCount != 2 || run.MovedCount != 0 {
		t.Errorf("run = %+v, want 2 messages, 0 moved", run)
	}
}
