package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/angvp/tango/db"
	"github.com/angvp/tango/mail"
	"github.com/angvp/tango/tasks"
)

// noticeKind is the kind of Task that tells one member about what they
// missed in one room.
const noticeKind = "chat.notify"

// dbTimeout bounds each database call made from a room's goroutine, which
// waits for it: an example's choice. A real chat would move this work off
// the room's path.
const dbTimeout = 5 * time.Second

// windows are how long a notice waits, so that messages arriving meanwhile
// ride in the same mail.
type windows struct {
	// Urgent is for a mention or a direct message.
	Urgent time.Duration
	// Digest is for any other message in a room the member is not in.
	Digest time.Duration
}

var defaultWindows = windows{Urgent: time.Minute, Digest: 10 * time.Minute}

// notice is all a Task holds: whom, and about which room. What is unread is
// worked out when it runs.
type notice struct {
	Room   string `json:"room"`
	Member string `json:"member"`
	Urgent bool   `json:"urgent"`
}

// chatService keeps the chat's messages and who has read them, and queues
// the notices.
type chatService struct {
	store   *db.Store
	metas   metas
	windows windows
	from    string
	kind    *tasks.Kind[notice]
	logger  *slog.Logger
}

func newChatService(store *db.Store, w windows) (*chatService, error) {
	m, err := newMetas()
	if err != nil {
		return nil, err
	}
	s := &chatService{store: store, metas: m, windows: w, from: "Chat <noreply@localhost>", logger: slog.Default()}
	s.kind = tasks.Define(noticeKind, s.runNotice)
	return s, nil
}

var mention = regexp.MustCompile(`@([A-Za-z0-9_]+)`)

// directParticipants returns the two people of a direct-message room, named
// "dm:alice:bob", and false for any other room.
func directParticipants(room string) ([]string, bool) {
	parts := strings.Split(room, ":")
	if len(parts) != 3 || parts[0] != "dm" || parts[1] == "" || parts[2] == "" || parts[1] == parts[2] {
		return nil, false
	}
	return parts[1:], true
}

func (s *chatService) logFailure(what string, err error) {
	s.logger.Error("chat: "+what, "error", err)
}

// join records that member is in room and has caught up with it.
func (s *chatService) join(room, member string) {
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	latest, err := s.latest(ctx, room)
	if err != nil {
		s.logFailure("find the latest message", err)
		return
	}
	if err := s.setRead(ctx, room, member, latest); err != nil {
		s.logFailure("record a join", err)
	}
}

// said keeps a message, marks it read by everyone in the room right now, and
// queues a notice for each member who is not.
func (s *chatService) said(room, sender, text string, present map[string]bool) {
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	message := ChatMessage{Room: room, Sender: sender, Text: text}
	if err := s.store.Create(ctx, s.metas.message, &message); err != nil {
		s.logFailure("keep a message", err)
		return
	}
	// A direct message's two people are its members from the first message.
	if people, ok := directParticipants(room); ok {
		for _, person := range people {
			if err := s.ensureMembership(ctx, room, person); err != nil {
				s.logFailure("record a direct message's member", err)
			}
		}
	}
	for member := range present {
		if err := s.setRead(ctx, room, member, message.ID); err != nil {
			s.logFailure("mark a message read", err)
		}
	}
	members, err := s.members(ctx, room)
	if err != nil {
		s.logFailure("list a room's members", err)
		return
	}
	_, direct := directParticipants(room)
	mentioned := map[string]bool{}
	for _, found := range mention.FindAllStringSubmatch(text, -1) {
		mentioned[found[1]] = true
	}
	for _, member := range members {
		if member == sender || present[member] {
			continue
		}
		s.queueNotice(ctx, notice{Room: room, Member: member, Urgent: direct || mentioned[member]})
	}
}

// queueNotice adds the notice's Task unless one of the same urgency is
// already waiting for the member in the room: that one will carry this
// message too, and a pending digest never delays an urgent notice.
func (s *chatService) queueNotice(ctx context.Context, n notice) {
	kind, wait := "digest", s.windows.Digest
	if n.Urgent {
		kind, wait = "urgent", s.windows.Urgent
	}
	err := s.kind.Enqueue(ctx, s.store, n, tasks.After(wait), tasks.Unique(kind+":"+pair(n.Room, n.Member)))
	if err != nil && !errors.Is(err, tasks.ErrAlreadyQueued) {
		s.logFailure("queue a notice", err)
	}
}

// runNotice is the handler of the notice Task: it mails what the member has
// not read and was not already mailed. When there is nothing, it sends
// nothing.
func (s *chatService) runNotice(ctx context.Context, n notice) error {
	membership, found, err := s.membership(ctx, s.store, n.Room, n.Member)
	if err != nil || !found {
		return err
	}
	notified, err := s.notified(ctx, s.store, n.Room, n.Member)
	if err != nil {
		return err
	}
	after := max(membership.ReadThrough, notified.Through)
	unread, err := s.unread(ctx, n.Room, n.Member, after)
	if err != nil || len(unread) == 0 {
		return err
	}
	recipient, found, err := s.email(ctx, n.Member)
	if err != nil {
		return err
	}
	if !found {
		// Nobody to mail: nothing a retry would change.
		return tasks.Permanent(fmt.Errorf("member %q has no email", n.Member))
	}
	message := mail.Message{From: s.from, To: recipient, Subject: noticeSubject(n, unread), Text: noticeText(n, unread)}
	// The mail and the marker go together: either both happen or neither, so
	// a retry never mails the same messages twice.
	return s.store.InTx(ctx, func(tx *db.Store) error {
		if err := tasks.EnqueueMail(ctx, tx, message); err != nil {
			return err
		}
		notified.Through, notified.NoticeAt = unread[len(unread)-1].ID, time.Now().UTC()
		return tx.Update(ctx, s.metas.notified, &notified)
	})
}

func noticeSubject(n notice, unread []ChatMessage) string {
	if n.Urgent {
		return fmt.Sprintf("%s: %d new for you", n.Room, len(unread))
	}
	return fmt.Sprintf("%s: %d new message(s)", n.Room, len(unread))
}

func noticeText(n notice, unread []ChatMessage) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You missed %d message(s) in %s:\n\n", len(unread), n.Room)
	for _, message := range unread {
		fmt.Fprintf(&b, "%s: %s\n", message.Sender, message.Text)
	}
	return b.String()
}

// --- queries ---

func (s *chatService) latest(ctx context.Context, room string) (int64, error) {
	var last ChatMessage
	filter := db.Cond("Room", db.OpEq, room)
	err := s.store.First(ctx, s.metas.message, db.Query{Filter: &filter, OrderBy: []string{"-ID"}}, &last)
	if errors.Is(err, db.ErrNotFound) {
		return 0, nil
	}
	return last.ID, err
}

func (s *chatService) unread(ctx context.Context, room, member string, after int64) ([]ChatMessage, error) {
	filter := db.And(db.Cond("Room", db.OpEq, room), db.Cond("ID", db.OpGt, after), db.Cond("Sender", db.OpNe, member))
	var rows []ChatMessage
	err := s.store.List(ctx, s.metas.message, db.Query{Filter: &filter, OrderBy: []string{"ID"}, Limit: 50}, &rows)
	return rows, err
}

func (s *chatService) members(ctx context.Context, room string) ([]string, error) {
	filter := db.Cond("Room", db.OpEq, room)
	var rows []Membership
	if err := s.store.List(ctx, s.metas.membership, db.Query{Filter: &filter}, &rows); err != nil {
		return nil, err
	}
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = row.Member
	}
	return names, nil
}

func (s *chatService) membership(ctx context.Context, store *db.Store, room, member string) (Membership, bool, error) {
	var row Membership
	filter := db.Cond("Pair", db.OpEq, pair(room, member))
	err := store.First(ctx, s.metas.membership, db.Query{Filter: &filter}, &row)
	if errors.Is(err, db.ErrNotFound) {
		return Membership{}, false, nil
	}
	return row, err == nil, err
}

func (s *chatService) ensureMembership(ctx context.Context, room, member string) error {
	_, found, err := s.membership(ctx, s.store, room, member)
	if err != nil || found {
		return err
	}
	row := Membership{Pair: pair(room, member), Room: room, Member: member}
	if err := s.store.Create(ctx, s.metas.membership, &row); err != nil {
		// The same member joining twice at once loses the race to the
		// unique key: the other row is the one wanted.
		if _, again, lookup := s.membership(ctx, s.store, room, member); lookup == nil && again {
			return nil
		}
		return err
	}
	return nil
}

// setRead moves a member's read marker forward, creating the membership.
func (s *chatService) setRead(ctx context.Context, room, member string, through int64) error {
	if err := s.ensureMembership(ctx, room, member); err != nil {
		return err
	}
	row, _, err := s.membership(ctx, s.store, room, member)
	if err != nil || row.ReadThrough >= through {
		return err
	}
	row.ReadThrough = through
	return s.store.Update(ctx, s.metas.membership, &row)
}

func (s *chatService) notified(ctx context.Context, store *db.Store, room, member string) (Notified, error) {
	var row Notified
	filter := db.Cond("Pair", db.OpEq, pair(room, member))
	err := store.First(ctx, s.metas.notified, db.Query{Filter: &filter}, &row)
	if errors.Is(err, db.ErrNotFound) {
		row = Notified{Pair: pair(room, member)}
		return row, store.Create(ctx, s.metas.notified, &row)
	}
	return row, err
}

func (s *chatService) email(ctx context.Context, name string) (string, bool, error) {
	var row Member
	filter := db.Cond("Name", db.OpEq, name)
	err := s.store.First(ctx, s.metas.member, db.Query{Filter: &filter}, &row)
	if errors.Is(err, db.ErrNotFound) {
		return "", false, nil
	}
	return row.Email, row.Email != "" && err == nil, err
}

// addMember creates or updates a member's email.
func (s *chatService) addMember(ctx context.Context, name, email string) error {
	var row Member
	filter := db.Cond("Name", db.OpEq, name)
	err := s.store.First(ctx, s.metas.member, db.Query{Filter: &filter}, &row)
	switch {
	case errors.Is(err, db.ErrNotFound):
		return s.store.Create(ctx, s.metas.member, &Member{Name: name, Email: email})
	case err != nil:
		return err
	}
	row.Email = email
	return s.store.Update(ctx, s.metas.member, &row)
}
