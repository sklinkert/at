package ig

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/igmarkets"
)

const epic = "CS.D.EURUSD.MINI.IP"

type body map[string]any

// server answers like the IG API.
type server struct {
	sync.Mutex
	t               *testing.T
	positions       []body
	transactions    []body
	confirmation    body
	confirmFailures int    // number of confirmations that fail first
	failPath        string // requests to this path fail
	sent            []body // orders, with the method IG sees
	requests        []string
}

func newTestBroker(t *testing.T) (*Broker, *server) {
	s := &server{t: t, confirmation: body{
		"dealStatus": "ACCEPTED", "status": "OPEN", "reason": "SUCCESS", "epic": epic, "level": 1.1, "limitLevel": 1.2, "stopLevel": 1.0,
		"dealReference": "REF1", "affectedDeals": []body{{"dealId": "DEAL1", "status": "OPENED"}},
	}}
	httpServer := httptest.NewServer(s)
	t.Cleanup(httpServer.Close)
	handle := igmarkets.New(igmarkets.DemoAPIURL, "key", "account", "user", "password")
	handle.APIURL = httpServer.URL
	return &Broker{igHandle: handle, instrument: epic, loc: time.UTC, confirmDelay: time.Millisecond}, s
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	defer s.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/gateway/deal")
	s.requests = append(s.requests, path)
	if s.failPath != "" && strings.HasPrefix(path, s.failPath) {
		http.Error(w, `{"errorCode":"refused"}`, http.StatusBadRequest)
		return
	}

	var response any
	switch {
	case path == "/positions/":
		response = body{"positions": s.positions}
	case path == "/positions/otc":
		order := body{}
		assert.NoError(s.t, json.NewDecoder(r.Body).Decode(&order))
		order["method"] = r.Method + r.Header.Get("_method")
		s.sent = append(s.sent, order)
		response = body{"dealReference": "REF1"}
	case strings.HasPrefix(path, "/confirms/"):
		assert.EqualStrings(s.t, "/confirms/REF1", path)
		if s.confirmFailures > 0 {
			s.confirmFailures--
			http.Error(w, `{"errorCode":"error.confirms.deal-not-found"}`, http.StatusNotFound)
			return
		}
		response = s.confirmation
	case path == "/history/transactions":
		assert.EqualStrings(s.t, "ALL_DEAL", r.URL.Query().Get("type"))
		from, err := time.ParseInLocation("2006-01-02T15:04:05", r.URL.Query().Get("from"), time.Local)
		assert.NoError(s.t, err)
		assert.EqualFloat64Tol(s.t, 24, time.Since(from).Hours(), 0.05)
		response = body{"transactions": s.transactions}
	default:
		http.NotFound(w, r)
		return
	}
	assert.NoError(s.t, json.NewEncoder(w).Encode(response))
}

func (s *server) count(path string) (count int) {
	s.Lock()
	defer s.Unlock()
	for _, request := range s.requests {
		if request == path {
			count++
		}
	}
	return count
}

func (s *server) lastOrder(keys ...string) string {
	s.Lock()
	defer s.Unlock()
	if len(s.sent) == 0 {
		return "no order"
	}
	var values []string
	for _, key := range keys {
		values = append(values, fmt.Sprint(s.sent[len(s.sent)-1][key]))
	}
	return strings.Join(values, " ")
}

func openPosition(direction string) body {
	return body{
		"market": body{"epic": epic},
		"position": body{
			"dealId": "DEAL1", "dealReference": "REF1", "direction": direction, "level": 1.1, "limitLevel": 1.2, "stopLevel": 1.0,
			"size": 2.5, "createdDateUTC": "2024-01-02T12:00:00",
		},
	}
}
