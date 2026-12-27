package ib

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/scmhub/ibapi"
	"github.com/sklinkert/at/pkg/assert"
)

func TestConnect_Problems(t *testing.T) {
	for want, change := range map[string]func(*server, *Config){
		"connection refused": func(s *server, _ *Config) { s.refuse = errRefused },
		"does not answer":    func(s *server, _ *Config) { s.accounts = nil },
		"real money":         func(s *server, _ *Config) { s.accounts = []string{"U123"} },
		"choose one":         func(s *server, _ *Config) { s.accounts = []string{account, "DU2"} },
		"DU9 not found":      func(_ *server, c *Config) { c.Account = "DU9" },
		"security def":       func(s *server, _ *Config) { s.details = nil },
		"found 2":            func(s *server, _ *Config) { s.details = append(s.details, s.details[0]) },
		"cannot read":        func(_ *server, c *Config) { _ = os.WriteFile(c.TradeFile, []byte("{"), 0o600) },
	} {
		t.Run(want, func(t *testing.T) {
			s, config := newServer(), Config{TradeFile: filepath.Join(t.TempDir(), "trades.json")}
			change(s, &config)
			_, err := connectTo(t, s, config)
			assert.ErrorIncludesMessage(t, want, err)
			assert.EqualInt(t, 1, s.disconnects)
		})
	}
}

func TestConnect_RealMoneyHasToBeAllowed(t *testing.T) {
	s := newServer()
	s.accounts = []string{"U123"}
	b, _ := connectTo(t, s, Config{RealMoney: true})
	assert.EqualStrings(t, "U123", b.config.Account)
	assert.True(t, b.file != "")
}

func TestConfig_DefaultsToPaperMoney(t *testing.T) {
	config := Config{}.withDefaults()
	assert.EqualStrings(t, "127.0.0.1 USD", config.Host+" "+config.Currency)
	assert.EqualInt(t, 4002, config.Port)
	config = Config{Host: "tws", Port: 1, ClientID: 2, Currency: "EUR"}.withDefaults()
	assert.True(t, config == Config{Host: "tws", Port: 1, ClientID: 2, Currency: "EUR"})
}

func TestParseTime(t *testing.T) {
	const want = "2026-01-05 15:30:00 +0000 UTC"
	assert.EqualStrings(t, want, parseTime("20260105 10:30:00 US/Eastern").String())
	assert.EqualStrings(t, want, parseTime("20260105 16:30:00 Europe/Berlin").String())
	assert.EqualStrings(t, want, parseTime("20260105-15:30:00").String())
	for _, unknown := range []string{"", "yesterday", "20260105 10:30:00 Mars/North", "x y US/Eastern"} {
		assert.True(t, time.Since(parseTime(unknown)) < time.Minute)
	}
}

func TestIsNotice(t *testing.T) {
	for _, code := range []int64{202, 399, 404, 2100, 2104, 2199, 10147, 10148} {
		assert.True(t, isNotice(code))
	}
	for _, code := range []int64{103, 110, 200, 201, 2099, 2200, 10349} {
		assert.True(t, !isNotice(code))
	}
}

func writeFrame(w io.Writer, payload string) {
	header := binary.BigEndian.AppendUint32(nil, uint32(len(payload)))
	_, _ = w.Write(append(header, payload...))
}

// TestNew_ChecksTheAccount uses the real client library and network connection.
func TestNew_ChecksTheAccount(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	assert.NoError(t.Fatalf, err)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.CopyN(io.Discard, conn, 4) // "API"
		var size uint32
		_ = binary.Read(conn, binary.BigEndian, &size)
		_, _ = io.CopyN(io.Discard, conn, int64(size))
		writeFrame(conn, "176\x0020260105 10:00:00 EST\x00")
		writeFrame(conn, "15\x001\x00U123\x00") // managed accounts
		writeFrame(conn, "9\x001\x0042\x00")    // next valid ID
		_, _ = io.Copy(io.Discard, conn)
	}()

	port := listener.Addr().(*net.TCPAddr).Port
	b, err := New(t.Context(), "AAPL", Config{Port: port})
	assert.ErrorIncludesMessage(t, "U123 is a real money account", err)
	assert.EqualInt(t, 42, int(b.session.nextID))

	assert.NoError(t, listener.Close())
	_, err = New(t.Context(), "AAPL", Config{Port: port})
	assert.True(t, errors.Is(err, ibapi.CONNECT_FAIL))
}
