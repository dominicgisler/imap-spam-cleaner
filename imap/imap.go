package imap

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/dominicgisler/imap-spam-cleaner/app"
	"github.com/dominicgisler/imap-spam-cleaner/logx"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	_ "github.com/emersion/go-message/charset"
	"github.com/emersion/go-message/mail"
)

// noopTimeout limits how long EnsureConnected waits for the server to answer.
var noopTimeout = 30 * time.Second

type Imap struct {
	client      *imapclient.Client
	cfg         app.Inbox
	uidValidity uint32
}

func New(cfg app.Inbox) (*Imap, error) {

	i := &Imap{
		cfg: cfg,
	}

	if err := i.connect(); err != nil {
		return nil, err
	}

	mailboxes, err := i.client.List("", "*", nil).Collect()
	if err != nil {
		logx.Warnf("failed to list mailboxes: %v", err)
		return i, nil
	}

	logx.Debug("Available mailboxes:")
	for _, l := range mailboxes {
		logx.Debugf("  - %s", l.Mailbox)
	}

	return i, nil
}

func (i *Imap) connect() error {

	var err error

	if i.cfg.TLS {
		i.client, err = imapclient.DialTLS(fmt.Sprintf("%s:%d", i.cfg.Host, i.cfg.Port), nil)
	} else {
		i.client, err = imapclient.DialInsecure(fmt.Sprintf("%s:%d", i.cfg.Host, i.cfg.Port), nil)
	}
	if err != nil {
		i.Close()
		return fmt.Errorf("failed to dial IMAP server: %w", err)
	}

	if err = i.client.Login(i.cfg.Username, i.cfg.Password).Wait(); err != nil {
		i.Close()
		return fmt.Errorf("failed to login: %w", err)
	}

	return nil
}

func (i *Imap) Close() {
	if i.client != nil {
		i.client.Logout()
		_ = i.client.Close()
		i.client = nil
	}
}

// EnsureConnected checks the connection and reopens it if the server dropped
// it, e.g. because it was idle for too long while messages were analyzed. It
// fails if the UIDs of the loaded messages aren't valid anymore.
func (i *Imap) EnsureConnected() error {

	if i.client != nil {
		client := i.client
		timer := time.AfterFunc(noopTimeout, func() { _ = client.Close() })
		err := client.Noop().Wait()
		timer.Stop()
		if err == nil {
			return nil
		}
		logx.Debugf("IMAP connection lost, reconnecting: %v", err)
		_ = client.Close()
	}

	if err := i.connect(); err != nil {
		return err
	}

	mbox, err := i.client.Select(i.cfg.Inbox, nil).Wait()
	if err != nil {
		i.Close()
		return fmt.Errorf("failed to select INBOX: %w", err)
	}

	// UIDs are only valid as long as UIDVALIDITY stays the same
	if mbox.UIDValidity != i.uidValidity {
		i.Close()
		return fmt.Errorf("UIDVALIDITY of %s changed, loaded messages are outdated", i.cfg.Inbox)
	}

	return nil
}

func (i *Imap) LoadMessages() ([]Message, error) {

	var err error
	var mbox *imap.SelectData
	var msgs []*imapclient.FetchMessageBuffer
	var mr *mail.Reader
	var p *mail.Part
	var messages []Message

	mbox, err = i.client.Select(i.cfg.Inbox, nil).Wait()
	if err != nil {
		return nil, fmt.Errorf("failed to select INBOX: %w", err)
	}
	i.uidValidity = mbox.UIDValidity
	logx.Debugf("Found %d messages in inbox", mbox.NumMessages)

	searchCrit := &imap.SearchCriteria{}
	if i.cfg.MinAge > 0 {
		searchCrit.Before = time.Now().Add(-i.cfg.MinAge)
	}
	if i.cfg.MaxAge > 0 {
		searchCrit.Since = time.Now().Add(-i.cfg.MaxAge)
	}

	uidRes, err := i.client.UIDSearch(searchCrit, nil).Wait()
	if err != nil {
		return nil, fmt.Errorf("could not search UIDs: %w", err)
	}

	logx.Debugf("Found %d UIDs in timerange", len(uidRes.AllUIDs()))
	if len(uidRes.AllUIDs()) == 0 {
		return nil, nil
	}

	fetchOptions := &imap.FetchOptions{
		Envelope:     true,
		InternalDate: true,
		UID:          true,
		BodySection: []*imap.FetchItemBodySection{
			{
				Peek: true,
			},
		},
	}

	msgs, err = i.client.Fetch(uidRes.All, fetchOptions).Collect()
	if err != nil {
		return nil, fmt.Errorf("failed to fetch messages: %w", err)
	}

	for _, msg := range msgs {
		var b []byte
		for _, buf := range msg.BodySection {
			b = buf.Bytes
			break
		}

		mr, err = mail.CreateReader(bytes.NewReader(b))
		if err != nil {
			logx.Warnf("failed to create message reader (msg.UID=%d): %v\n", msg.UID, err)
			continue
		}

		var rawHeader []byte
		headers := mr.Header.Fields()
		for headers.Next() {
			headerBytes, err := headers.Raw()
			if err != nil {
				logx.Warnf("failed to read message fields: %v\n", err)
				continue
			}
			rawHeader = append(rawHeader, headerBytes...)
		}

		message := Message{
			UID:         msg.UID,
			DeliveredTo: mr.Header.Get("Delivered-To"),
			From:        mr.Header.Get("From"),
			To:          mr.Header.Get("To"),
			Cc:          mr.Header.Get("Cc"),
			Bcc:         mr.Header.Get("Bcc"),
			Subject:     msg.Envelope.Subject,
			Contents:    []string{},
			Date:        msg.InternalDate,
			Raw:         b,
			RawHeader:   rawHeader,
		}

		if i.cfg.MinAge > 0 && message.Date.After(time.Now().Add(-i.cfg.MinAge)) || i.cfg.MaxAge > 0 && message.Date.Before(time.Now().Add(-i.cfg.MaxAge)) {
			logx.Debugf("skipping message because date is not in range (msg.UID=%d)", msg.UID)
			continue
		}

		for {
			p, err = mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				logx.Warnf("failed to read message part (msg.UID=%d): %v\n", msg.UID, err)
				break
			}

			switch p.Header.(type) {
			case *mail.InlineHeader:
				if b, err = io.ReadAll(p.Body); err != nil {
					logx.Warnf("failed to read message body (msg.UID=%d): %v\n", msg.UID, err)
					break
				}
				message.Contents = append(message.Contents, string(b))
			}
		}

		messages = append(messages, message)
	}

	return messages, nil
}

func (i *Imap) MarkRead(uid imap.UID) error {
	uidSet := imap.UIDSet{}
	uidSet.AddNum(uid)
	if err := i.client.Store(uidSet, &imap.StoreFlags{
		Op:     imap.StoreFlagsAdd,
		Silent: true,
		Flags:  []imap.Flag{imap.FlagSeen},
	}, nil).Close(); err != nil {
		return err
	}
	return nil
}

func (i *Imap) MoveMessage(uid imap.UID, mailbox string) error {
	uidSet := imap.UIDSet{}
	uidSet.AddNum(uid)
	if _, err := i.client.Move(uidSet, mailbox).Wait(); err != nil {
		return err
	}
	return nil
}
