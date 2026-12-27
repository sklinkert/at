package ig

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/tick"
	"github.com/sklinkert/igmarkets"
)

// newStreamBroker is connected to a server that sends the updates after the subscription.
func newStreamBroker(t *testing.T, subscribeReply string, updates ...string) *Broker {
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	mux.HandleFunc("/gateway/deal/session", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(igmarkets.SessionVersion2{LightstreamerEndpoint: server.URL, CurrentAccountId: "ACCOUNT"})
	})
	mux.HandleFunc("/lightstreamer", func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{Subprotocols: []string{igmarkets.LightstreamerProtocolVersion}}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		send := func(line string) { _ = conn.WriteMessage(websocket.TextMessage, []byte(line+"\r\n")) }
		for {
			_, message, err := conn.ReadMessage()
			if err != nil {
				return
			}
			command, parameters, _ := strings.Cut(string(message), "\r\n")
			values, _ := url.ParseQuery(parameters)
			switch command {
			case "wsok":
				send("WSOK")
			case "create_session":
				send("CONOK,SESSION,50000,5000,host")
			case "control":
				if values.Get("LS_op") != "add" {
					continue
				}
				assert.EqualStrings(t, "PRICE:ACCOUNT:"+epic, values.Get("LS_group"))
				send(strings.NewReplacer("REQUEST", values.Get("LS_reqId"), "SUBSCRIPTION", values.Get("LS_subId")).Replace(subscribeReply))
				for _, update := range updates {
					send("U," + values.Get("LS_subId") + ",1," + update)
				}
			}
		}
	})
	handle := igmarkets.New(igmarkets.DemoAPIURL, "key", "account", "user", "password")
	handle.APIURL = server.URL
	return &Broker{igHandle: handle, instrument: epic}
}

func TestReceivePrices(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	now := time.Now().Truncate(time.Millisecond)
	update := func(bid, ask string, at time.Time) string {
		return fmt.Sprintf("%s|%s|^9|%d", bid, ask, at.UnixMilli())
	}
	b := newStreamBroker(t, "SUBOK,SUBSCRIPTION,1,14",
		update("1.1", "1.2", now.Add(-time.Hour)), // price from before the start
		update("1.3", "1.4", now),
		update("", "1.5", now), // empty means unchanged
		update("1.6", "", now), // bid above ask
		update("1.4", "", now),
	)

	var prices []string
	err := b.receivePrices(ctx, func(currentTick tick.Tick) {
		assert.EqualStrings(t, epic, currentTick.Instrument)
		assert.EqualTime(t, now, currentTick.Datetime)
		prices = append(prices, currentTick.Bid.String()+"/"+currentTick.Ask.String())
		if len(prices) == 3 {
			stop()
		}
	})
	assert.ErrorIncludesMessage(t, "closed", err)
	assert.EqualStrings(t, "1.3/1.4 1.3/1.5 1.4/1.5", strings.Join(prices, " "))
}

func TestReceivePrices_Fails(t *testing.T) {
	unexpected := func(tick.Tick) { t.Error("unexpected price") }
	b := newStreamBroker(t, "REQERR,REQUEST,17,no permission")
	assert.ErrorIncludesMessage(t, "no permission", b.receivePrices(t.Context(), unexpected))

	b, s := newTestBroker(t)
	s.failPath = "/session"
	assert.ErrorIncludesMessage(t, "refused", b.receivePrices(t.Context(), unexpected))
}
