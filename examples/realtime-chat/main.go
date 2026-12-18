package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/angvp/tango"
	tangojwt "github.com/angvp/tango/auth/jwt"
	"github.com/angvp/tango/db"
	"github.com/angvp/tango/mail"
	"github.com/angvp/tango/realtime"
	realtimews "github.com/angvp/tango/realtime/websocket"
	"github.com/angvp/tango/tasks"

	"realtime-chat/migrations"

	_ "modernc.org/sqlite"
)

var exampleSecret = []byte("example-only-secret-not-for-production-use")

// idleTimeout is deliberately short (a real chat app would use minutes,
// not milliseconds) so this example's own integration test doesn't need
// to wait long for the idle-timer demonstration to fire.
const idleTimeout = 300 * time.Millisecond

func main() {
	os.Exit(run())
}

func run() int {
	jwtService, err := newJWTService()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	own := parseOwnFlags(os.Args[1:])
	if own.issueToken != "" {
		token, err := jwtService.Issue(own.issueToken, 15*time.Minute)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(token)
		return 0
	}

	dsn, err := tango.LoadDBConfigFromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	sqlDB, err := sql.Open(dsn.Driver, dsn.Source)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer sqlDB.Close()
	service, err := newChatService(db.NewStore(sqlDB, dsn.Dialect), defaultWindows)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if own.addMember != "" {
		name, email, found := strings.Cut(own.addMember, "=")
		if !found || name == "" || email == "" {
			fmt.Fprintln(os.Stderr, "-add-member takes name=email")
			return 1
		}
		if err := service.addMember(context.Background(), name, email); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}

	hub, err := newChatHub(service)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// Development only: every notice is printed here. A real deployment
	// passes mail.SMTPSenderFromEnv() instead.
	config := exampleConfig(service, hub, jwtService, mail.WriterSender(os.Stdout))
	// -check, -migrate and -worker are tanGO's.
	if handled, err := tango.DispatchFlags(config, sqlDB, dsn.Dialect, migrations.Migrations); handled || err != nil {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}

	// signal.NotifyContext is the host's own responsibility — tanGO never
	// installs OS signal handling itself. Canceling this ctx (Ctrl-C or
	// SIGTERM) triggers ServeContext's graceful shutdown: draining
	// in-flight connections, then stopping hub.Close via the registered
	// "chat-hub" Lifecycle.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Println("listening on", config.Addr)
	if err := tango.ServeContext(ctx, config, sqlDB, dsn.Dialect); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// ownFlags are the example's own flags, which tanGO's parser does not know.
type ownFlags struct {
	issueToken string
	addMember  string
}

// parseOwnFlags reads the example's flags from args. Anything else, such as
// -migrate, is tanGO's: it makes the parse fail, and the result is empty.
func parseOwnFlags(args []string) ownFlags {
	ownflag := flag.NewFlagSet("realtime-chat", flag.ContinueOnError)
	ownflag.SetOutput(io.Discard)
	issueToken := ownflag.String("issue-token", "", "issue a development-only JWT for this subject and exit")
	addMember := ownflag.String("add-member", "", "add or update a member, as name=email, and exit")
	if err := ownflag.Parse(args); err != nil {
		return ownFlags{}
	}
	return ownFlags{issueToken: *issueToken, addMember: *addMember}
}

func newJWTService() (*tangojwt.Service, error) {
	return tangojwt.NewService(
		tangojwt.Key{ID: "example-v1", Secret: exampleSecret},
		nil,
		"realtime-chat-example",
		"realtime-chat-example",
	)
}

func newChatHub(service *chatService) (*realtime.Hub, error) {
	return realtime.NewHub(func(room string) realtime.Logic {
		return &chatLogic{service: service, room: room, present: map[string]bool{}}
	}, realtime.Options{})
}

// authenticate verifies a JWT carried as a query-string token — WebSocket
// handshakes are initiated by browser client code that cannot always set a
// custom Authorization header, which is exactly the case jwt.QueryToken
// exists for (see docs/guides/jwt-auth.md). Prefer jwt.BearerToken wherever the
// transport allows it; this example demonstrates the query-token path
// specifically because WebSocket is the concrete case that needs it.
func authenticate(jwtService *tangojwt.Service) realtimews.Authenticate {
	extract := tangojwt.QueryToken("token")
	return func(r *http.Request) (realtime.Principal, error) {
		token, err := extract(r)
		if err != nil {
			return realtime.Principal{}, err
		}
		claims, err := jwtService.Verify(token)
		if err != nil {
			return realtime.Principal{}, err
		}
		return realtime.Principal{UserID: claims.Subject}, nil
	}
}

func buildRegistry(service *chatService, hub *realtime.Hub, jwtService *tangojwt.Service, sender mail.Sender, extra ...tasks.Option) (*tango.Registry, error) {
	registry, err := tango.BuildRegistry(exampleConfig(service, hub, jwtService, sender, extra...))
	if err != nil {
		return nil, err
	}
	if err := registry.RunRegistration(); err != nil {
		return nil, err
	}
	return registry, nil
}

func exampleConfig(service *chatService, hub *realtime.Hub, jwtService *tangojwt.Service, sender mail.Sender, extra ...tasks.Option) tango.Config {
	roomID := func(ctx *tango.Context) (string, error) { return ctx.Param("id"), nil }
	view := realtimews.View(hub, authenticate(jwtService), roomID)

	app := tango.NewApp("realtime-chat", func(registry *tango.Registry) error {
		for _, m := range []any{Member{}, ChatMessage{}, Membership{}, Notified{}} {
			if err := registry.Models().Register(m); err != nil {
				return err
			}
		}
		// The worker tasks.New installs runs this kind.
		if err := registry.RegisterTaskKind(service.kind); err != nil {
			return err
		}
		if err := registry.Routes().Include("/", tango.URLs{
			tango.Path(http.MethodGet, "/rooms/{id}/ws", view, tango.Name("chat-ws")),
		}); err != nil {
			return err
		}
		return registry.RegisterLifecycle(tango.Lifecycle{
			Name: "chat-hub",
			Stop: hub.Close,
		})
	})
	// The address is TANGO_ADDR, else the PORT hosting platforms set, else :8000.
	config := tango.LoadConfigFromEnv(tango.WithPortFromEnv())
	// One notice at a time, so two notices for the same member never race
	// on what was already mailed.
	config.InstalledApps = []tango.App{tasks.New(service.store, append([]tasks.Option{tasks.WithMail(sender), tasks.Concurrency(1)}, extra...)...), app}
	return config
}

// chatLogic is one room of the chat: a broadcast room with join/leave
// notices and a per-user idle timer. Messages are kept, and a member who is
// not in the room when one is said is told by mail. The room's goroutine is
// the only one that touches present, so it needs no lock.
type chatLogic struct {
	service *chatService
	room    string
	// present is who is connected to this room now.
	present map[string]bool
}

func (l *chatLogic) Handle(rc *realtime.RoomContext, ev realtime.Event) error {
	switch ev.Kind {
	case realtime.EventJoin:
		l.present[ev.Principal.UserID] = true
		l.service.join(l.room, ev.Principal.UserID)
		// EventJoin fires after membership is installed, so the joiner is
		// already in the room — BroadcastExcept keeps them from seeing
		// their own "joined" notice. EventLeave doesn't need the same
		// treatment: membership is removed before Handle runs for it, so
		// Broadcast already excludes the leaver naturally.
		return rc.BroadcastExcept(ev.Principal.UserID, []byte(ev.Principal.UserID+" joined"))
	case realtime.EventLeave:
		delete(l.present, ev.Principal.UserID)
		return rc.Broadcast([]byte(ev.Principal.UserID + " left"))
	case realtime.EventAction:
		if err := rc.ResetTimer("idle:"+ev.Principal.UserID, idleTimeout); err != nil {
			return err
		}
		l.service.said(l.room, ev.Principal.UserID, string(ev.Payload), l.present)
		return rc.BroadcastExcept(ev.Principal.UserID, append([]byte(ev.Principal.UserID+": "), ev.Payload...))
	case realtime.EventTimer:
		userID := strings.TrimPrefix(ev.Timer, "idle:")
		return rc.Broadcast([]byte(userID + " is idle"))
	}
	return nil
}

func (*chatLogic) Snapshot(_ *realtime.RoomContext, p realtime.Principal) ([]byte, error) {
	return []byte("welcome " + p.UserID), nil
}

// Frame makes the room framed: every payload a member receives, the join
// snapshot first, starts with its per-connection sequence as a decimal line
// ("1\nwelcome alice"). A client that sees 3 after 1 knows it missed a frame,
// and a reconnect restarts at 1. tanGO defines no wire format; this envelope
// is the host's choice. See the sequenced frames section of the
// [realtime guide](../../docs/guides/realtime-websockets.md).
func (*chatLogic) Frame(_ realtime.Principal, seq uint64, payload []byte) ([]byte, error) {
	framed := make([]byte, 0, len(payload)+21)
	framed = strconv.AppendUint(framed, seq, 10)
	framed = append(framed, '\n')
	return append(framed, payload...), nil
}
