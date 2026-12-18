package main

import (
	"fmt"
	"time"

	"github.com/angvp/tango/model"
)

// Member is a person who can sign in to the chat: the JWT subject is Name,
// and Email is where notices go.
type Member struct {
	ID    int64  `tango:"pk"`
	Name  string `tango:"varchar=64,unique"`
	Email string `tango:"varchar=254"`
}

// ChatMessage is one message said in a room, kept so a notice can say what
// was missed.
type ChatMessage struct {
	ID        int64  `tango:"pk"`
	Room      string `tango:"varchar=100,index"`
	Sender    string `tango:"varchar=64"`
	Text      string
	CreatedAt time.Time `tango:"created"`
}

// Membership says a member has joined a room, and how far they have read it:
// the id of the last message they saw live or caught up to by joining. Only
// the room's own goroutine writes it.
type Membership struct {
	ID          int64  `tango:"pk"`
	Pair        string `tango:"varchar=200,unique"`
	Room        string `tango:"varchar=100,index"`
	Member      string `tango:"varchar=64"`
	ReadThrough int64
}

// Notified is how far the notices to a member of a room have gone: the id of
// the last message a notice already carried. Only the notice's handler
// writes it, so a second notice never repeats the first.
type Notified struct {
	ID       int64  `tango:"pk"`
	Pair     string `tango:"varchar=200,unique"`
	Through  int64
	NoticeAt time.Time
}

// pair is the key of one member in one room.
func pair(room, member string) string { return room + "\x1f" + member }

// metas holds the metadata of the models, independent of any registry.
type metas struct {
	member, message, membership, notified model.ModelMeta
}

func newMetas() (metas, error) {
	registry := model.NewRegistry()
	for _, m := range []any{Member{}, ChatMessage{}, Membership{}, Notified{}} {
		if err := registry.Register(m); err != nil {
			return metas{}, err
		}
	}
	var out metas
	for name, dest := range map[string]*model.ModelMeta{"Member": &out.member, "ChatMessage": &out.message, "Membership": &out.membership, "Notified": &out.notified} {
		meta, ok := registry.Get(name)
		if !ok {
			return metas{}, fmt.Errorf("model %s is not registered", name)
		}
		*dest = meta
	}
	return out, nil
}
