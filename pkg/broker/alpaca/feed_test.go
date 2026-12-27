package alpaca

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alpacahq/alpaca-trade-api-go/v3/marketdata"
	"github.com/coder/websocket"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
	"github.com/vmihailenco/msgpack/v5"
)

type message map[string]any

// The type must be the first field, so this cannot be a map.
type priceMessage struct {
	Type   string    `msgpack:"T"`
	Symbol string    `msgpack:"S"`
	Price  float64   `msgpack:"p"`
	Time   time.Time `msgpack:"t"`
}

// streamServer sends the trades after login and subscription.
func streamServer(t *testing.T, login message, trades ...priceMessage) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.EqualStrings(t, "/iex", r.URL.Path)
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		send := func(messages any) {
			data, _ := msgpack.Marshal(messages)
			_ = conn.Write(r.Context(), websocket.MessageBinary, data)
		}
		send([]message{{"T": "success", "msg": "connected"}})
		_, _, _ = conn.Read(r.Context())
		send([]message{login})
		_, _, _ = conn.Read(r.Context())
		send([]message{{"T": "subscription", "trades": []string{"AAPL"}}})
		send(trades)
		_, _, _ = conn.Read(r.Context())
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestListenToPriceFeed(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	url := streamServer(t, message{"T": "success", "msg": "authenticated"},
		priceMessage{"t", "AAPL", 100.5, noon}, priceMessage{"t", "AAPL", 0, noon}, priceMessage{"t", "AAPL", 101, noon.Add(2 * time.Second)})
	b := &Broker{ctx: ctx, instrument: "AAPL", streamURL: url, config: Config{APIKey: "key", APISecret: "secret", Feed: marketdata.IEX}}

	var ticks []tick.Tick
	b.ListenToPriceFeed(func(currentTick tick.Tick) {
		ticks = append(ticks, currentTick)
		if len(ticks) == 2 {
			stop()
		}
	})
	assert.EqualInt(t.Fatalf, 2, len(ticks)) // without the price of 0
	assert.EqualStrings(t, "100.5 100.5", ticks[0].Bid.String()+" "+ticks[0].Ask.String())
	assert.EqualStrings(t, "101", ticks[1].Bid.String())
	assert.EqualTime(t, noon.Add(2*time.Second), ticks[1].Datetime)
}

func TestListenToPriceFeed_StopsIfTheLoginFails(t *testing.T) {
	url := streamServer(t, message{"T": "error", "code": 402, "msg": "auth failed"})
	b := &Broker{ctx: t.Context(), instrument: "AAPL", streamURL: url, config: Config{APIKey: "key", APISecret: "wrong", Feed: marketdata.IEX}}
	b.ListenToPriceFeed(func(tick.Tick) { t.Error("unexpected price") })
}
