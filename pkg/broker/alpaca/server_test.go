package alpaca

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alpacahq/alpaca-trade-api-go/v3/alpaca"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/pkg/assert"
)

var noon = time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)

// server behaves like Alpaca: orders wait until fill is called, and there is
// one position per stock.
type server struct {
	sync.Mutex
	t            *testing.T
	orders       []*alpaca.Order
	held         decimal.Decimal
	account      alpaca.Account
	failRequests string // method and path prefix, e.g. "POST /v2/orders"
	keepCanceled bool   // canceling has no effect
	fillClosing  bool   // closing orders are filled shortly after they were placed
	requests     []string
}

func newBroker(t *testing.T) (*Broker, *server) {
	t.Helper()
	s := &server{t: t}
	url := s.start()
	b, err := New(t.Context(), "AAPL", Config{APIKey: "key", APISecret: "secret", BaseURL: url})
	assert.NoError(t.Fatalf, err)
	b.pollInterval, b.cancelTimeout, b.closeTimeout = time.Millisecond, 50*time.Millisecond, 200*time.Millisecond
	return b, s
}

func (s *server) start() string {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v2/account", func(w http.ResponseWriter, _ *http.Request) { s.reply(w, s.account) })
	mux.HandleFunc("GET /v2/positions/{symbol}", s.getPosition)
	mux.HandleFunc("GET /v2/orders", s.getOrders)
	mux.HandleFunc("POST /v2/orders", s.placeOrder)
	mux.HandleFunc("DELETE /v2/orders/{id}", s.cancelOrder)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.Lock()
		defer s.Unlock()
		request := r.Method + " " + r.URL.Path
		s.requests = append(s.requests, request)
		if s.failRequests != "" && strings.HasPrefix(request, s.failRequests) {
			s.fail(w, http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	s.t.Cleanup(httpServer.Close)
	return httpServer.URL
}

func (s *server) reply(w http.ResponseWriter, body any) {
	assert.NoError(s.t, json.NewEncoder(w).Encode(body))
}

func (s *server) fail(w http.ResponseWriter, status int) {
	w.WriteHeader(status)
	_, _ = fmt.Fprint(w, `{"code": 1, "message": "refused"}`)
}

func (s *server) getPosition(w http.ResponseWriter, _ *http.Request) {
	if s.held.IsZero() {
		s.fail(w, http.StatusNotFound)
		return
	}
	side := "long"
	if s.held.IsNegative() {
		side = "short"
	}
	s.reply(w, alpaca.Position{Symbol: "AAPL", Qty: s.held, Side: side})
}

func (s *server) getOrders(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	assert.EqualStrings(s.t, "all asc true AAPL", strings.Join([]string{query.Get("status"), query.Get("direction"), query.Get("nested"), query.Get("symbols")}, " "))
	after, _ := time.Parse(time.RFC3339, query.Get("after"))
	limit, _ := strconv.Atoi(query.Get("limit"))
	page := []*alpaca.Order{}
	for _, order := range s.orders {
		if order.SubmittedAt.After(after) && len(page) < limit {
			page = append(page, order)
		}
	}
	s.reply(w, page)
}

func (s *server) placeOrder(w http.ResponseWriter, r *http.Request) {
	var request alpaca.PlaceOrderRequest
	assert.NoError(s.t, json.NewDecoder(r.Body).Decode(&request))
	at := noon.Add(time.Duration(len(s.orders)) * time.Minute)
	order := &alpaca.Order{
		ID: fmt.Sprintf("order-%d", len(s.orders)+1), ClientOrderID: request.ClientOrderID, Symbol: request.Symbol, Qty: request.Qty,
		Side: request.Side, Type: request.Type, TimeInForce: request.TimeInForce, OrderClass: request.OrderClass,
		LimitPrice: request.LimitPrice, Status: "new", SubmittedAt: at, UpdatedAt: at,
	}
	exitSide := alpaca.Sell
	if request.Side == alpaca.Sell {
		exitSide = alpaca.Buy
	}
	if request.TakeProfit != nil {
		order.Legs = append(order.Legs, alpaca.Order{ID: order.ID + "-target", Side: exitSide, Status: "held", LimitPrice: request.TakeProfit.LimitPrice})
	}
	if request.StopLoss != nil {
		order.Legs = append(order.Legs, alpaca.Order{ID: order.ID + "-stop", Side: exitSide, Status: "held", StopPrice: request.StopLoss.StopPrice})
	}
	s.orders = append(s.orders, order)
	s.reply(w, order)
	if s.fillClosing && strings.HasPrefix(order.ClientOrderID, closePrefix) {
		time.AfterFunc(10*time.Millisecond, func() { s.fill(order.ID, order.Qty.InexactFloat64(), 100, true) })
	}
}

func (s *server) find(id string) *alpaca.Order {
	for _, order := range s.orders {
		if order.ID == id {
			return order
		}
		for i := range order.Legs {
			if order.Legs[i].ID == id {
				return &order.Legs[i]
			}
		}
	}
	s.t.Fatalf("order %s not found", id)
	return nil
}

func (s *server) cancelOrder(w http.ResponseWriter, r *http.Request) {
	order := s.find(r.PathValue("id"))
	if !isActive(*order) {
		s.fail(w, http.StatusUnprocessableEntity)
		return
	}
	if !s.keepCanceled {
		order.Status = "canceled"
	}
	w.WriteHeader(http.StatusNoContent)
}

// fill executes size shares of the order. The last fill completes it.
func (s *server) fill(id string, size, price float64, last bool) {
	s.Lock()
	defer s.Unlock()
	order := s.find(id)
	qty, average := decimal.NewFromFloat(size), decimal.NewFromFloat(price)
	order.FilledQty, order.FilledAvgPrice, order.Status = qty, &average, "partially_filled"
	order.UpdatedAt = noon.Add(time.Hour)
	if last {
		filledAt := noon.Add(2 * time.Hour)
		order.Status, order.FilledAt = "filled", &filledAt
	}
	if order.Side == alpaca.Sell {
		qty = qty.Neg()
	}
	s.held = s.held.Add(qty)
}

func (s *server) placed() int {
	s.Lock()
	defer s.Unlock()
	return len(slices.DeleteFunc(slices.Clone(s.requests), func(request string) bool { return request != "POST /v2/orders" }))
}
