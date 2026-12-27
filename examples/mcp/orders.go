package main

import (
	"net/http"
	"strings"
	"sync"

	"github.com/angvp/tango"
	"github.com/angvp/tango/auth/jwt"
)

// Order is what both an HTTP client and an agent read.
type Order struct {
	ID     string   `json:"id"`
	Status string   `json:"status" doc:"One of packed, shipped or delivered."`
	Notes  []string `json:"notes"`
}

// OrderFilter is the input of the list route.
type OrderFilter struct {
	Status string `query:"status" doc:"Only orders in this state." check:"oneof=packed shipped delivered"`
}

// OrderID is the input of the route of one order.
type OrderID struct {
	ID string `path:"order_id" doc:"An id from list_orders, such as A101."`
}

// NewNote is the input of the note route: the order in its path, and the body.
type NewNote struct {
	OrderID string `path:"order_id" doc:"An id from list_orders, such as A101."`
	Text    string `json:"text" doc:"What to write on the order, in one sentence." check:"required,max=200"`
}

// shop keeps its orders in memory; a real application uses a db.Store.
type shop struct {
	mu     sync.Mutex
	orders []Order
}

func newShop() *shop {
	return &shop{orders: []Order{{ID: "A101", Status: "shipped"}, {ID: "A102", Status: "packed"}}}
}

func (s *shop) routes(tokens *jwt.Service) tango.URLs {
	return tango.URLs{
		tango.JSONPath("GET", "/", s.list, tango.Doc(tango.RouteDoc{
			Summary: "List orders, newest last.",
			Tool:    "list_orders",
		})),
		tango.JSONPath("GET", "/{order_id}/", s.get, tango.Doc(tango.RouteDoc{
			Summary: "Get one order with its status and notes.",
			Tool:    "get_order",
		})),
		// The same guard answers a client and an agent without a token.
		tango.JSONPath("POST", "/{order_id}/notes/", s.addNote, tango.Strict(),
			tango.Use(tokens.Middleware(jwt.BearerToken)), jwt.RequireToken(),
			tango.Doc(tango.RouteDoc{
				Summary: "Write a note on an order. Staff only.",
				Tool:    "add_order_note",
			})),
	}
}

func (s *shop) list(_ *tango.Context, in OrderFilter) ([]Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	found := []Order{}
	for _, order := range s.orders {
		if in.Status == "" || order.Status == in.Status {
			found = append(found, order)
		}
	}
	return found, nil
}

func (s *shop) get(_ *tango.Context, in OrderID) (Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	order, err := s.find(in.ID)
	if err != nil {
		return Order{}, err
	}
	return *order, nil
}

func (s *shop) addNote(ctx *tango.Context, in NewNote) (Order, error) {
	if strings.TrimSpace(in.Text) == "" {
		return Order{}, &tango.Error{Status: http.StatusUnprocessableEntity, Message: "the note is empty", Code: "empty_note"}
	}
	claims, _ := jwt.FromContext(ctx.Context())
	s.mu.Lock()
	defer s.mu.Unlock()
	order, err := s.find(in.OrderID)
	if err != nil {
		return Order{}, err
	}
	// A new slice: an Order already returned still shares the old one.
	order.Notes = append(append([]string{}, order.Notes...), claims.Subject+": "+in.Text)
	return *order, nil
}

// find must be called with the lock held.
func (s *shop) find(id string) (*Order, error) {
	for i := range s.orders {
		if s.orders[i].ID == id {
			return &s.orders[i], nil
		}
	}
	return nil, &tango.Error{Status: http.StatusNotFound, Message: "no order has this id; list_orders shows them", Code: "not_found"}
}
