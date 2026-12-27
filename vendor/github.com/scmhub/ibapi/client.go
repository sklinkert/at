/*
EClient is the main struct to use from API user's point of view.
It takes care of almost everything:
  - implementing the requests
  - creating the answer decoder
  - creating the connection to TWS/IBGW

The user just needs to override EWrapper methods to receive the answers.
*/
package ibapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/scmhub/ibapi/protobuf"
	"google.golang.org/protobuf/proto"
)

type ConnState int

const (
	DISCONNECTED ConnState = iota
	CONNECTING
	CONNECTED
)

func (cs ConnState) String() string {
	switch cs {
	case DISCONNECTED:
		return "disconnected"
	case CONNECTING:
		return "connecting"
	case CONNECTED:
		return "connected"
	default:
		return "unknown connection state"
	}
}

// MsgEncoder efficiently encodes messages for IB API
type MsgEncoder struct {
	buf     bytes.Buffer
	session *clientSession
}

// NewMsgEncoder creates a new MsgEncoder with an initial number of fields and server version
func NewMsgEncoder(nFields int, eClient *EClient) *MsgEncoder {
	return eClient.ready.Load().newMsgEncoder(nFields)
}

func (c *clientSession) newMsgEncoder(nFields int) *MsgEncoder {
	me := &MsgEncoder{session: c}
	me.buf.Grow(8*nFields + 4)

	// Reserve 4 bytes for the message size header
	me.buf.Write([]byte{0, 0, 0, 0})
	return me
}

// encodeMsgID encodes a message ID with appropriate format based on server version
func (me *MsgEncoder) encodeMsgID(msgID int64) *MsgEncoder {
	if me.session.serverVersion >= MIN_SERVER_VER_PROTOBUF {
		// Encode as raw int (4 bytes, byte-swapped)
		me.encodeRawInt64(msgID)
	} else {
		// Encode as a regular field (string + delimiter)
		me.encodeInt64(msgID)
	}
	return me
}

// encodeField encodes a value of any supported type
func (me *MsgEncoder) encodeField(v any) *MsgEncoder {
	switch val := v.(type) {
	case int:
		return me.encodeInt(val)
	case int64:
		return me.encodeInt64(val)
	case float64:
		return me.encodeFloat64(val)
	case string:
		return me.encodeString(val)
	case bool:
		return me.encodeBool(val)
	case []byte:
		return me.encodeBytes(val)
	case Decimal:
		return me.encodeDecimal(val)
	default:
		// Convert to string as fallback
		return me.encodeString(fmt.Sprintf("%v", val))
	}
}

// encodeFileds encode many fields
func (me *MsgEncoder) encodeFields(v ...any) *MsgEncoder {
	for _, f := range v {
		me.encodeField(f)
	}
	return me
}

// encodeInt adds an int value to the message
func (me *MsgEncoder) encodeInt(v int) *MsgEncoder {
	me.buf.WriteString(strconv.Itoa(v))
	me.buf.WriteByte(delim)
	return me
}

// encodeInt64 adds an int64 value to the message
func (me *MsgEncoder) encodeInt64(v int64) *MsgEncoder {
	me.buf.WriteString(strconv.FormatInt(v, 10))
	me.buf.WriteByte(delim)
	return me
}

// encodeInt64 adds a raw int64 value to the message
func (me *MsgEncoder) encodeRawInt64(v int64) *MsgEncoder {
	var arrayOfBytes [RAW_INT_LEN]byte
	binary.BigEndian.PutUint32(arrayOfBytes[:], uint32(v))
	me.buf.Write(arrayOfBytes[:])
	return me
}

// encodeFloat64 adds a float64 value to the message
func (me *MsgEncoder) encodeFloat64(v float64) *MsgEncoder {
	me.buf.WriteString(strconv.FormatFloat(v, 'f', -1, 64))
	me.buf.WriteByte(delim)
	return me
}

// encodeString adds a string value to the message
func (me *MsgEncoder) encodeString(v string) *MsgEncoder {
	me.buf.WriteString(v)
	me.buf.WriteByte(delim)
	return me
}

// encodeBool adds a boolean value to the message
func (me *MsgEncoder) encodeBool(v bool) *MsgEncoder {
	if v {
		me.buf.WriteByte('1')
	} else {
		me.buf.WriteByte('0')
	}
	me.buf.WriteByte(delim)
	return me
}

// encodeBytes adds raw bytes to the message
func (me *MsgEncoder) encodeBytes(v []byte) *MsgEncoder {
	me.buf.Write(v)
	me.buf.WriteByte(delim)
	return me
}

// encodeBytes adds raw bytes to the message
//
//nolint:unparam // returns *MsgEncoder for chaining, consistent with every other encode* method
func (me *MsgEncoder) encodeProto(v []byte) *MsgEncoder {
	me.buf.Write(v)
	return me
}

// encodeDecimal adds a Decimal value to the message
func (me *MsgEncoder) encodeDecimal(v Decimal) *MsgEncoder {
	me.buf.WriteString(DecimalToString(v))
	me.buf.WriteByte(delim)
	return me
}

// encodeTagValues adds a slice of TagValue to the message
//
//nolint:unparam // returns *MsgEncoder for chaining, consistent with every other encode* method
func (me *MsgEncoder) encodeTagValues(v []TagValue) *MsgEncoder {
	for _, tv := range v {
		me.buf.WriteString(tv.Tag)
		me.buf.WriteString("=")
		me.buf.WriteString(tv.Value)
		me.buf.WriteString(";")
	}
	me.buf.WriteByte(delim)
	return me
}

// encodeContract adds a Contract's fields to the message.
//
//nolint:unparam // returns *MsgEncoder for chaining, consistent with every other encode* method
func (me *MsgEncoder) encodeContract(v *Contract) *MsgEncoder {
	me.encodeInt64(v.ConID)
	me.encodeString(v.Symbol)
	me.encodeString(v.SecType)
	me.encodeString(v.LastTradeDateOrContractMonth)
	me.encodeFloatMax(v.Strike)
	me.encodeString(v.Right)
	me.encodeString(v.Multiplier)
	me.encodeString(v.Exchange)
	me.encodeString(v.PrimaryExchange)
	me.encodeString(v.Currency)
	me.encodeString(v.LocalSymbol)
	me.encodeString(v.TradingClass)
	me.encodeBool(v.IncludeExpired)
	return me
}

// encodeIntMax adds an int64 value to the message, handling UNSET_INT
//
//nolint:unparam // returns *MsgEncoder for chaining, consistent with every other encode* method
func (me *MsgEncoder) encodeIntMax(v int64) *MsgEncoder {
	if v == UNSET_INT {
		me.buf.WriteByte(delim)
		return me
	}
	return me.encodeInt64(v)
}

// encodeFloatMax adds a float64 value to the message, handling UNSET_FLOAT
//
//nolint:unparam // returns *MsgEncoder for chaining, consistent with every other encode* method
func (me *MsgEncoder) encodeFloatMax(v float64) *MsgEncoder {
	if v == UNSET_FLOAT {
		me.buf.WriteByte(delim)
		return me
	}
	return me.encodeFloat64(v)
}

// // encodeDecimalMax adds a Decimal value to the message, handling UNSET_DECIMAL
// func (me *MsgEncoder) encodeDecimalMax(v Decimal) *MsgEncoder {
// 	if v == UNSET_DECIMAL {
// 		me.buf.WriteByte(delim)
// 		return me
// 	}
// 	return me.encodeDecimal(v)
// }

// Bytes finalizes the message by writing the size header and returning the complete message
func (me *MsgEncoder) Bytes() []byte {
	// Get the final buffer bytes
	result := me.buf.Bytes()

	// Calculate message size (excluding the 4-byte header)
	msgSize := len(result) - 4

	if msgSize > MAX_MSG_LEN {
		log.Error().Int("msgSize", msgSize).Msg("Message size exceeds maximum allowed size")
		me.session.wrapper.Error(NO_VALID_ID, currentTimeMillis(), BAD_LENGTH.Code, BAD_LENGTH.Msg, "")
		return nil
	}

	// Write the size back into the header
	binary.BigEndian.PutUint32(result[:4], uint32(msgSize))

	return result
}

// Reset resets the buffer for reuse while maintaining its capacity
func (me *MsgEncoder) Reset() {
	me.buf.Reset()
	// Reserve 4 bytes for the message size header
	me.buf.Write([]byte{0, 0, 0, 0})
}

// EClient is the main struct to use from API user's point of view.
type EClient struct {
	mu                   sync.Mutex
	wrapper              EWrapper
	connectOptions       string
	optionalCapabilities string
	// active includes the in-flight handshake. ready is the last session safe
	// for request encoders to read (its negotiated fields are immutable).
	active *clientSession
	ready  atomic.Pointer[clientSession]
}

type clientSession struct {
	disconnectOnce       sync.Once
	disconnectErr        error
	clientID             int64
	connectOptions       string
	optionalCapabilities string
	conn                 *Connection
	serverVersion        Version
	connTime             string
	connState            int32
	writer               *bufio.Writer
	scanner              *bufio.Scanner
	wrapper              EWrapper
	reqChan              chan []byte
	ctx                  context.Context
	cancel               context.CancelFunc
	extraAuth            bool
	wg                   sync.WaitGroup
}

// NewEClient returns a reusable API client.
func NewEClient(wrapper EWrapper) *EClient {
	if wrapper == nil {
		wrapper = &Wrapper{}
	}
	c := &EClient{wrapper: wrapper}
	ctx, cancel := context.WithCancel(context.Background())
	c.ready.Store(newClientSession(wrapper, ctx, cancel))
	return c
}

func newClientSession(wrapper EWrapper, ctx context.Context, cancel context.CancelFunc) *clientSession {
	conn := &Connection{wrapper: wrapper}
	scanner := bufio.NewScanner(conn)
	scanner.Split(scanFields)
	scanner.Buffer(make([]byte, 4096), MAX_MSG_LEN)
	return &clientSession{
		wrapper:       wrapper,
		conn:          conn,
		serverVersion: -1,
		writer:        bufio.NewWriter(conn),
		scanner:       scanner,
		reqChan:       make(chan []byte, 10),
		ctx:           ctx,
		cancel:        cancel,
	}
}

func (c *clientSession) setConnState(state ConnState) {
	cs := ConnState(atomic.LoadInt32(&c.connState))
	atomic.StoreInt32(&c.connState, int32(state))
	log.Debug().Stringer("from", cs).Stringer("to", state).Msg("connection state changed")
}

// request is a goroutine that will get the req from reqChan and send it to TWS.
// The caller must call c.wg.Add(1) before starting this goroutine.
func (c *clientSession) request() {
	log.Debug().Msg("requester started")
	defer log.Debug().Msg("requester ended")

	defer c.wg.Done()

	for {
		select {
		case <-c.ctx.Done():
			return
		case req := <-c.reqChan:
			log.Trace().Bytes("req", req).Msg("sending request")
			if !c.IsConnected() {
				c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
				c.cancel()
				return
			}
			nn, err := c.writer.Write(req)
			if err != nil {
				log.Error().Err(err).Int("nbytes", nn).Bytes("reqMsg", req).Msg("requester write error")
				// Let the session watcher dispose the client; the requester must
				// return before teardown can join the session goroutines.
				c.cancel()
				return
			}
			err = c.writer.Flush()
			if err != nil {
				log.Error().Err(err).Bytes("reqMsg", req).Msg("requester flush error")
				c.cancel()
				return
			}
		}
	}
}

func (c *clientSession) validateInvalidSymbols(host string) error {
	if host != "" && !isASCIIPrintable(host) {
		return errors.New(host)
	}
	if c.connectOptions != "" && !isASCIIPrintable(c.connectOptions) {
		return errors.New(c.connectOptions)
	}
	if c.optionalCapabilities != "" && !isASCIIPrintable(c.optionalCapabilities) {
		return errors.New(c.optionalCapabilities)
	}
	return nil
}

func (c *clientSession) useProtoBuf(msgID int64) bool {
	if version, exists := PROTOBUF_MSG_IDS[msgID]; exists {
		return version <= c.serverVersion
	}
	return false
}

// startAPI initiates the message exchange between the client application and the TWS/IB Gateway.
func (c *clientSession) startAPI() error {

	if c.useProtoBuf(START_API) {
		return c.startApiProtoBuf(createStartApiRequestProto(c.clientID, c.optionalCapabilities))
	}

	if !c.conn.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return NOT_CONNECTED
	}

	const VERSION = 2

	msg := makeField(VERSION) + makeField(c.clientID)

	if c.serverVersion >= MIN_SERVER_VER_OPTIONAL_CAPABILITIES {
		msg += makeField(c.optionalCapabilities)
	}
	var payload []byte
	if c.serverVersion >= MIN_SERVER_VER_PROTOBUF {
		idBytes := make([]byte, 4)
		binary.BigEndian.PutUint32(idBytes, uint32(START_API))
		payload = append(idBytes, []byte(msg)...)
	} else {
		payload = []byte(makeField(START_API) + msg)

	}

	msgLen := uint32(len(payload))
	bs := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(bs[:4], msgLen)
	copy(bs[4:], payload)

	log.Debug().Bytes("req", bs).Msg("sending startAPI")
	if _, err := c.writer.Write(bs); err != nil {
		return err
	}
	if err := c.writer.Flush(); err != nil {
		return err
	}

	return nil
}

func (c *clientSession) startApiProtoBuf(startApiRequestProto *protobuf.StartApiRequest) error {

	if !c.conn.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return NOT_CONNECTED
	}

	me := c.newMsgEncoder(4)

	me.encodeMsgID(START_API + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(startApiRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return err
	}

	me.encodeProto(msg)

	payload := me.Bytes()
	if payload == nil {
		return fmt.Errorf("failed to encode START_API protobuf payload")
	}

	if _, err := c.writer.Write(payload); err != nil {
		return err
	}

	return c.writer.Flush()
}

// Connect must be called before any other.
// The same client can reconnect after a failed attempt or a disconnect.
// Wait for NextValidID before sending requests; Connect returning alone does not
// indicate that TWS has completed session initialization.
func (c *EClient) Connect(host string, port int, clientID int64) error {
	return c.ConnectContext(context.Background(), host, port, clientID)
}

// ConnectContext uses ctx for the dial and handshake. After startup, use
// Disconnect to close the session. To interrupt startup, cancel ctx and wait
// for ConnectContext to return before calling Disconnect.
func (c *EClient) ConnectContext(ctx context.Context, host string, port int, clientID int64) error {
	_, err := c.connect(ctx, host, port, clientID)
	return err
}

func (client *EClient) connect(ctx context.Context, host string, port int, clientID int64) (*clientSession, error) {
	client.mu.Lock()
	if client.active != nil && ConnState(atomic.LoadInt32(&client.active.connState)) != DISCONNECTED {
		client.mu.Unlock()
		client.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ALREADY_CONNECTED.Code, ALREADY_CONNECTED.Msg, "")
		return nil, ALREADY_CONNECTED
	}
	// The context returned by Ctx before the first Connect belongs to the first attempt.
	idle := client.ready.Load()
	lifetime, cancel := idle.ctx, idle.cancel
	if client.active != nil {
		lifetime, cancel = context.WithCancel(context.Background())
	}
	c := newClientSession(client.wrapper, lifetime, cancel)
	c.clientID = clientID
	c.connectOptions = client.connectOptions
	c.optionalCapabilities = client.optionalCapabilities
	c.setConnState(CONNECTING)
	client.active = c
	client.mu.Unlock()

	if err := c.handshake(ctx, host, port); err != nil {
		c.cancel()
		_ = c.conn.disconnect()
		c.setConnState(DISCONNECTED)
		return nil, err
	}

	// Register startup work before publishing the session. A close can then
	// wait safely even while EReader is registering its goroutines.
	c.wg.Add(1)
	c.setConnState(CONNECTED)
	client.ready.Store(c)
	c.wg.Add(1)
	go c.request()
	decoder := &EDecoder{wrapper: c.wrapper, serverVersion: c.serverVersion}
	EReader(c.ctx, c.cancel, c.scanner, decoder, &c.wg)
	c.wg.Done()
	c.wrapper.ConnectAck()
	go func() {
		<-c.ctx.Done()
		if err := c.disconnect(); err != nil {
			log.Error().Err(err).Msg("Disconnect error in watcher")
		}
	}()
	log.Debug().Msg("IB Client Connected!")
	return c, nil
}

func (c *clientSession) handshake(ctx context.Context, host string, port int) error {
	if err := c.validateInvalidSymbols(host); err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), INVALID_SYMBOL.Code, INVALID_SYMBOL.Msg+err.Error(), "")
		return err
	}

	// Connecting to IB server
	log.Info().Str("host", host).Int("port", port).Int64("clientID", c.clientID).Msg("Connecting to IB server")
	if err := c.conn.connectContext(ctx, host, port); err != nil {
		log.Error().Err(CONNECT_FAIL).Msg("Connection fail")
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), CONNECT_FAIL.Code, CONNECT_FAIL.Msg, "")
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return CONNECT_FAIL
	}

	socket := c.conn.getConn()
	if deadline, ok := ctx.Deadline(); ok {
		_ = socket.SetDeadline(deadline)
	}
	stopCancel := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stopCancel()

	// HandShake with the TWS or GateWay to ensure the version,
	log.Debug().Msg("Handshake with TWS or GateWay")

	head := []byte("API\x00")

	connectOptions := ""
	if c.connectOptions != "" {
		connectOptions = " " + c.connectOptions
	}
	sizeofCV := make([]byte, 4)
	clientVersion := fmt.Appendf(nil, "v%d..%d%s", MIN_CLIENT_VER, MAX_CLIENT_VER, connectOptions)

	binary.BigEndian.PutUint32(sizeofCV, uint32(len(clientVersion)))

	var msg bytes.Buffer
	msg.Write(head)
	msg.Write(sizeofCV)
	msg.Write(clientVersion)

	log.Debug().Bytes("header", msg.Bytes()).Msg("Sending handshake header")

	if _, err := c.writer.Write(msg.Bytes()); err != nil {
		return err
	}

	if err := c.writer.Flush(); err != nil {
		return err
	}

	log.Debug().Msg("Receiving handshake Info")

	// scan once to get server info
	if !c.scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := c.scanner.Err(); err != nil {
			return err
		}
		return io.EOF
	}

	// Init server info
	msgBytes := c.scanner.Bytes()
	serverInfo := splitMsgBytes(msgBytes)
	if len(serverInfo) < 2 {
		return fmt.Errorf("incomplete IBKR handshake")
	}
	v, _ := strconv.Atoi(string(serverInfo[0]))
	c.serverVersion = v
	if c.serverVersion < MIN_SERVER_VER_SUPPORTED {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UNSUPPORTED_VERSION.Code, UNSUPPORTED_VERSION.Msg, "")
		return UNSUPPORTED_VERSION
	}

	c.connTime = string(serverInfo[1])
	log.Info().Int("serverVersion", v).Str("connectionTime", c.connTime).Msg("Handshake completed")

	if err := c.startAPI(); err != nil {
		return err
	}
	if !stopCancel() {
		return ctx.Err()
	}
	return socket.SetDeadline(time.Time{})
}

// ConnectWithGracefulShutdown connects and sets up signal handling for graceful shutdown.
// This is a convenience for simple apps. Advanced users should handle signals themselves.
func (c *EClient) ConnectWithGracefulShutdown(host string, port int, clientID int64) error {
	session, err := c.connect(context.Background(), host, port, clientID)
	if err != nil {
		return err
	}
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		defer signal.Stop(sigChan)
		select {
		case <-session.ctx.Done():
			return
		case <-sigChan:
		}
		log.Warn().Msg("detected termination signal, shutting down gracefully")
		if err := session.disconnect(); err != nil {
			log.Error().Err(err).Msg("error disconnecting on termination signal")
		}
		os.Exit(0)
	}()
	return nil
}

// Disconnect terminates the connections with TWS.
// Calling this function does not cancel orders that have already been sent.
// To interrupt connection establishment, cancel the ConnectContext context and
// wait for it to return before calling Disconnect. Concurrent Disconnect calls
// are supported once connection establishment has returned.
func (c *EClient) Disconnect() error {
	return c.ready.Load().disconnect()
}

func (c *clientSession) disconnect() error {
	closed := false
	c.disconnectOnce.Do(func() {
		if ConnState(atomic.LoadInt32(&c.connState)) != CONNECTED {
			return
		}
		c.cancel()
		c.disconnectErr = c.conn.disconnect()
		c.wg.Wait()
		c.setConnState(DISCONNECTED)
		closed = true
	})
	if closed {
		c.wrapper.ConnectionClosed()
	}
	return c.disconnectErr
}

func (c *EClient) Ctx() context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active != nil {
		return c.active.ctx
	}
	return c.ready.Load().ctx
}

// IsConnected checks connection to TWS or Gateway.
func (c *EClient) IsConnected() bool { return c.ready.Load().IsConnected() }

func (c *clientSession) IsConnected() bool {
	return c.conn.IsConnected() && ConnState(atomic.LoadInt32(&c.connState)) == CONNECTED
}

// enqueue releases blocked callers when this session stops consuming requests.
func (c *clientSession) enqueue(payload []byte) {
	select {
	case c.reqChan <- payload:
	case <-c.ctx.Done():
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
	}
}

// OptionalCapabilities returns the configured optional capabilities.
func (c *EClient) OptionalCapabilities() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.optionalCapabilities
}

// SetOptionalCapabilities configures the capabilities advertised on the next handshake.
func (c *EClient) SetOptionalCapabilities(optCapts string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.optionalCapabilities = optCapts
}

// SetConnectionOptions configures the options for a subsequent handshake.
func (c *EClient) SetConnectionOptions(connectOptions string) {
	c.mu.Lock()
	if c.active != nil && ConnState(atomic.LoadInt32(&c.active.connState)) != DISCONNECTED {
		c.mu.Unlock()
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ALREADY_CONNECTED.Code, ALREADY_CONNECTED.Msg, "")
		return
	}
	c.connectOptions = connectOptions
	c.mu.Unlock()
}

// ReqCurrentTime asks the current system time on the server side.
func (client *EClient) ReqCurrentTime() {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_CURRENT_TIME) {
		c.reqCurrentTimeProtoBuf(createCurrentTimeRequestProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_CURRENT_TIME).encodeInt(VERSION)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqCurrentTimeProtoBuf(currentTimeRequestProto *protobuf.CurrentTimeRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_CURRENT_TIME + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(currentTimeRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ServerVersion returns the version of the TWS instance to which the API application is connected.
func (client *EClient) ServerVersion() Version {
	c := client.ready.Load()
	return c.serverVersion
}

// SetServerLogLevel sets the log level of the server.
// logLevel can be:
// 1 = SYSTEM
// 2 = ERROR	(default)
// 3 = WARNING
// 4 = INFORMATION
// 5 = DETAIL
func (client *EClient) SetServerLogLevel(logLevel int64) {
	c := client.ready.Load()
	if c.useProtoBuf(SET_SERVER_LOGLEVEL) {
		c.setServerLogLevelProtoBuf(createSetServerLogLevelRequestProto(logLevel))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(SET_SERVER_LOGLEVEL).encodeInt(VERSION).encodeInt64(logLevel)

	c.enqueue(me.Bytes())
}

func (c *clientSession) setServerLogLevelProtoBuf(SetServerLogLevelRequest *protobuf.SetServerLogLevelRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(SET_SERVER_LOGLEVEL + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(SetServerLogLevelRequest)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ConnectionTime is the time the API application made a connection to TWS.
func (client *EClient) TWSConnectionTime() string {
	c := client.ready.Load()
	return c.connTime
}

//	##########################################################################
//	#		Market Data
// 	##########################################################################

// ReqMktData Call this function to request market data.
// The market data will be returned by the tickPrice and tickSize events.
// reqID, the ticker id must be a unique value. When the market data returns it will be identified by this tag. This is also used when canceling the market data.
// contract contains a description of the Contract for which market data is being requested.
// genericTickList is a commma delimited list of generic tick types. Tick types can be found in the Generic Tick Types page.
// Prefixing w/ 'mdoff' indicates that top mkt data shouldn't tick. You can specify the news source by postfixing w/ ':<source>. Example: "mdoff,292:FLY+BRF"
// snapshot checks to return a single snapshot of Market data and have the market data subscription cancel.
// Do not enter any genericTicklist values if you use snapshots.
// regulatorySnapshot: With the US Value Snapshot Bundle for stocks, regulatory snapshots are available for 0.01 USD each.
// mktDataOptions is for internal use only.Use default value XYZ.
func (client *EClient) ReqMktData(reqID int64, contract *Contract, genericTickList string, snapshot bool, regulatorySnapshot bool, mktDataOptions []TagValue) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_MKT_DATA) {
		c.reqMarketDataProtoBuf(createMarketDataRequestProto(reqID, contract, genericTickList, snapshot, regulatorySnapshot, mktDataOptions))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_DELTA_NEUTRAL && contract.DeltaNeutralContract != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support delta-neutral orders.", "")
		return
	}
	if c.serverVersion < MIN_SERVER_VER_REQ_MKT_DATA_CONID && contract.ConID > 0 {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support conId parameter.", "")
		return
	}
	if c.serverVersion < MIN_SERVER_VER_TRADING_CLASS && contract.TradingClass != "" {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support tradingClass parameter in reqMktData.", "")
		return
	}

	const VERSION = 11

	me := c.newMsgEncoder(30)

	me.encodeMsgID(REQ_MKT_DATA).encodeInt(VERSION).encodeInt64(reqID)

	if c.serverVersion >= MIN_SERVER_VER_REQ_MKT_DATA_CONID {
		me.encodeInt64(contract.ConID)
	}

	me.encodeString(contract.Symbol)
	me.encodeString(contract.SecType)
	me.encodeString(contract.LastTradeDateOrContractMonth)
	me.encodeFloatMax(contract.Strike)
	me.encodeString(contract.Right)
	me.encodeString(contract.Multiplier) // srv v15 and above
	me.encodeString(contract.Exchange)
	me.encodeString(contract.PrimaryExchange)
	me.encodeString(contract.Currency)
	me.encodeString(contract.LocalSymbol)

	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeString(contract.TradingClass)
	}

	// Send combo legs for BAG requests (srv v8 and above)
	if contract.SecType == "BAG" {
		comboLegsCount := len(contract.ComboLegs)
		me.encodeInt(comboLegsCount)
		for _, comboLeg := range contract.ComboLegs {
			me.encodeInt64(comboLeg.ConID)
			me.encodeInt64(comboLeg.Ratio)
			me.encodeString(comboLeg.Action)
			me.encodeString(comboLeg.Exchange)
		}
	}

	if c.serverVersion >= MIN_SERVER_VER_DELTA_NEUTRAL {
		if contract.DeltaNeutralContract != nil {
			me.encodeBool(true)
			me.encodeInt64(contract.DeltaNeutralContract.ConID)
			me.encodeFloat64(contract.DeltaNeutralContract.Delta)
			me.encodeFloat64(contract.DeltaNeutralContract.Price)
		} else {
			me.encodeBool(false)
		}
	}

	me.encodeString(genericTickList)
	me.encodeBool(snapshot)

	if c.serverVersion >= MIN_SERVER_VER_REQ_SMART_COMPONENTS {
		me.encodeBool(regulatorySnapshot)
	}

	// send mktDataOptions parameter
	if c.serverVersion >= MIN_SERVER_VER_LINKING {
		me.encodeTagValues(mktDataOptions)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqMarketDataProtoBuf(marketDataRequestProto *protobuf.MarketDataRequest) {

	reqID := NO_VALID_ID
	if marketDataRequestProto.ReqId != nil {
		reqID = int64(*marketDataRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(30)

	me.encodeMsgID(REQ_MKT_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(marketDataRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelMktData stops the market data flow for the specified TickerId.
func (client *EClient) CancelMktData(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_MKT_DATA) {
		c.cancelMarketDataProtoBuf(createCancelMarketDataProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 2

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_MKT_DATA).encodeInt(VERSION).encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelMarketDataProtoBuf(cancelMarketDataProto *protobuf.CancelMarketData) {

	reqID := NO_VALID_ID
	if cancelMarketDataProto.ReqId != nil {
		reqID = int64(*cancelMarketDataProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_MKT_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelMarketDataProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqMarketDataType changes the market data type.
//
// The API can receive frozen market data from Trader Workstation. Frozen market data is the last data recorded in our system.
// During normal trading hours, the API receives real-time market data.
// If you use this function, you are telling TWS to automatically switch to frozen market data after the close. Then, before the opening of the next
// trading day, market data will automatically switch back to real-time market data.
// marketDataType:
//
//	1 -> realtime streaming market data
//	2 -> frozen market data
//	3 -> delayed market data
//	4 -> delayed frozen market data
func (client *EClient) ReqMarketDataType(marketDataType int64) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_MARKET_DATA_TYPE) {
		c.reqMarketDataTypeProtoBuf(createMarketDataTypeRequestProto(marketDataType))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_MARKET_DATA_TYPE {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support market data type requests.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_MARKET_DATA_TYPE).encodeInt(VERSION).encodeInt64(marketDataType)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqMarketDataTypeProtoBuf(marketDataTypeRequestProto *protobuf.MarketDataTypeRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_MARKET_DATA_TYPE + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(marketDataTypeRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqSmartComponents request the smartComponents.
func (client *EClient) ReqSmartComponents(reqID int64, bboExchange string) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_SMART_COMPONENTS) {
		c.reqSmartComponentsProtoBuf(createSmartComponentsRequestProto(reqID, bboExchange))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_SMART_COMPONENTS {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support smart components request.", "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_SMART_COMPONENTS).encodeInt64(reqID).encodeString(bboExchange)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqSmartComponentsProtoBuf(smartComponentsRequestProto *protobuf.SmartComponentsRequest) {

	reqID := NO_VALID_ID
	if smartComponentsRequestProto.ReqId != nil {
		reqID = int64(*smartComponentsRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_SMART_COMPONENTS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(smartComponentsRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqMarketRule requests the market rule.
func (client *EClient) ReqMarketRule(marketRuleID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_MARKET_RULE) {
		c.reqMarketRuleProtoBuf(createMarketRuleRequestProto(marketRuleID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_MARKET_RULES {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support market rule requests.", "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_MARKET_RULE).encodeInt64(marketRuleID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqMarketRuleProtoBuf(marketRuleRequestProto *protobuf.MarketRuleRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_MARKET_RULE + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(marketRuleRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqTickByTickData request the tick-by-tick data.
// tickType is "Last", "AllLast", "BidAsk" or "MidPoint".
// numberOfTicks is the number of ticks or 0 for unlimited.
// ignoreSize will ignore bid/ask ticks that only update the size if true.
// Result will be delivered via wrapper.TickByTickAllLast() wrapper.TickByTickBidAsk() wrapper.TickByTickMidPoint().
func (client *EClient) ReqTickByTickData(reqID int64, contract *Contract, tickType string, numberOfTicks int64, ignoreSize bool) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_TICK_BY_TICK_DATA) {
		c.reqTickByTickDataProtoBuf(createTickByTickRequestProto(reqID, contract, tickType, numberOfTicks, ignoreSize))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_TICK_BY_TICK {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support tick-by-tick data requests.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_TICK_BY_TICK_IGNORE_SIZE {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support ignoreSize and numberOfTicks parameters in tick-by-tick data requests.", "")
		return
	}

	me := c.newMsgEncoder(17)

	me.encodeMsgID(REQ_TICK_BY_TICK_DATA)

	me.encodeInt64(reqID)
	me.encodeInt64(contract.ConID)
	me.encodeString(contract.Symbol)
	me.encodeString(contract.SecType)
	me.encodeString(contract.LastTradeDateOrContractMonth)
	me.encodeFloatMax(contract.Strike)
	me.encodeString(contract.Right)
	me.encodeString(contract.Multiplier)
	me.encodeString(contract.Exchange)
	me.encodeString(contract.PrimaryExchange)
	me.encodeString(contract.Currency)
	me.encodeString(contract.LocalSymbol)
	me.encodeString(contract.TradingClass)
	me.encodeString(tickType)

	if c.serverVersion >= MIN_SERVER_VER_TICK_BY_TICK_IGNORE_SIZE {
		me.encodeInt64(numberOfTicks).encodeBool(ignoreSize)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqTickByTickDataProtoBuf(tickByTickRequestProto *protobuf.TickByTickRequest) {

	reqID := NO_VALID_ID
	if tickByTickRequestProto.ReqId != nil {
		reqID = int64(*tickByTickRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(17)

	me.encodeMsgID(REQ_TICK_BY_TICK_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(tickByTickRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelTickByTickData cancel the tick-by-tick data
func (client *EClient) CancelTickByTickData(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_TICK_BY_TICK_DATA) {
		c.cancelTickByTickDataProtoBuf(createCancelTickByTickProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_TICK_BY_TICK {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support tick-by-tick data requests.", "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_TICK_BY_TICK_DATA).encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelTickByTickDataProtoBuf(cancelTickByTickProto *protobuf.CancelTickByTick) {

	reqID := NO_VALID_ID
	if cancelTickByTickProto.ReqId != nil {
		reqID = int64(*cancelTickByTickProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_TICK_BY_TICK_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelTickByTickProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Options
// 	##########################################################################

// CalculateImpliedVolatility calculates the implied volatility of the option.
// Result will be delivered via wrapper.TickOptionComputation().
func (client *EClient) CalculateImpliedVolatility(reqID int64, contract *Contract, optionPrice float64, underPrice float64, miscOptions []TagValue) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_CALC_IMPLIED_VOLAT) {
		c.calculateImpliedVolatilityProtoBuf(createCalculateImpliedVolatilityRequestProto(reqID, contract, optionPrice, underPrice, miscOptions))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_CALC_IMPLIED_VOLAT {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support calculateImpliedVolatility req.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_TRADING_CLASS && contract.TradingClass != "" {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support tradingClass parameter in calculateImpliedVolatility.", "")
		return
	}

	const VERSION = 3

	me := c.newMsgEncoder(19)

	me.encodeMsgID(REQ_CALC_IMPLIED_VOLAT)

	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	me.encodeInt64(contract.ConID)
	me.encodeString(contract.Symbol)
	me.encodeString(contract.SecType)
	me.encodeString(contract.LastTradeDateOrContractMonth)
	me.encodeFloatMax(contract.Strike)
	me.encodeString(contract.Right)
	me.encodeString(contract.Multiplier)
	me.encodeString(contract.Exchange)
	me.encodeString(contract.PrimaryExchange)
	me.encodeString(contract.Currency)
	me.encodeString(contract.LocalSymbol)

	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeString(contract.TradingClass)
	}

	me.encodeFloat64(optionPrice)
	me.encodeFloat64(underPrice)

	if c.serverVersion >= MIN_SERVER_VER_LINKING {
		me.encodeTagValues(miscOptions)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) calculateImpliedVolatilityProtoBuf(calculateImpliedVolatilityRequestProto *protobuf.CalculateImpliedVolatilityRequest) {

	reqID := NO_VALID_ID
	if calculateImpliedVolatilityRequestProto.ReqId != nil {
		reqID = int64(*calculateImpliedVolatilityRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(19)

	me.encodeMsgID(REQ_CALC_IMPLIED_VOLAT + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(calculateImpliedVolatilityRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelCalculateImpliedVolatility cancels a request to calculate volatility for a supplied option price and underlying price.
func (client *EClient) CancelCalculateImpliedVolatility(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_CALC_IMPLIED_VOLAT) {
		c.cancelCalculateImpliedVolatilityProtoBuf(createCancelCalculateImpliedVolatilityProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_CALC_IMPLIED_VOLAT {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support calculateImpliedVolatility req.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_CALC_IMPLIED_VOLAT)

	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelCalculateImpliedVolatilityProtoBuf(cancelCalculateImpliedVolatilityProto *protobuf.CancelCalculateImpliedVolatility) {

	reqID := NO_VALID_ID
	if cancelCalculateImpliedVolatilityProto.ReqId != nil {
		reqID = int64(*cancelCalculateImpliedVolatilityProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_CALC_IMPLIED_VOLAT + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelCalculateImpliedVolatilityProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CalculateOptionPrice calculate the price of the option
// Call this function to calculate price for a supplied option volatility and underlying price.
// Result will be delivered via wrapper.TickOptionComputation().
func (client *EClient) CalculateOptionPrice(reqID int64, contract *Contract, volatility float64, underPrice float64, miscOptions []TagValue) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_CALC_OPTION_PRICE) {
		c.calculateOptionPriceProtoBuf(createCalculateOptionPriceRequestProto(reqID, contract, volatility, underPrice, miscOptions))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_CALC_IMPLIED_VOLAT {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support calculateImpliedVolatility req.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_TRADING_CLASS {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support tradingClass parameter in calculateImpliedVolatility.", "")
		return
	}

	const VERSION = 2

	me := c.newMsgEncoder(19)

	me.encodeMsgID(REQ_CALC_OPTION_PRICE)

	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	me.encodeInt64(contract.ConID)
	me.encodeString(contract.Symbol)
	me.encodeString(contract.SecType)
	me.encodeString(contract.LastTradeDateOrContractMonth)
	me.encodeFloatMax(contract.Strike)
	me.encodeString(contract.Right)
	me.encodeString(contract.Multiplier)
	me.encodeString(contract.Exchange)
	me.encodeString(contract.PrimaryExchange)
	me.encodeString(contract.Currency)
	me.encodeString(contract.LocalSymbol)

	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeString(contract.TradingClass)
	}

	me.encodeFloat64(volatility)
	me.encodeFloat64(underPrice)

	if c.serverVersion >= MIN_SERVER_VER_LINKING {
		me.encodeTagValues(miscOptions)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) calculateOptionPriceProtoBuf(calculateOptionPriceRequestProto *protobuf.CalculateOptionPriceRequest) {

	reqID := NO_VALID_ID
	if calculateOptionPriceRequestProto.ReqId != nil {
		reqID = int64(*calculateOptionPriceRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(19)

	me.encodeMsgID(REQ_CALC_OPTION_PRICE + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(calculateOptionPriceRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelCalculateOptionPrice cancels the calculation of option price.
func (client *EClient) CancelCalculateOptionPrice(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_CALC_OPTION_PRICE) {
		c.cancelCalculateOptionPriceProtoBuf(createCancelCalculateOptionPriceProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_CALC_IMPLIED_VOLAT {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support calculateImpliedVolatility req.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_CALC_OPTION_PRICE)

	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelCalculateOptionPriceProtoBuf(cancelCalculateOptionPriceProto *protobuf.CancelCalculateOptionPrice) {

	reqID := NO_VALID_ID
	if cancelCalculateOptionPriceProto.ReqId != nil {
		reqID = int64(*cancelCalculateOptionPriceProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_CALC_OPTION_PRICE + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelCalculateOptionPriceProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ExerciseOptions exercises the option defined by the contract.
// reqId is the ticker id and must be a unique value.
// contract contains a description of the contract to be exercised.
// exerciseAction specifies whether you want the option to lapse or be exercised.
//
//	Values: 1 = exercise, 2 = lapse.
//
// exerciseQuantity is the quantity you want to exercise.
// account is the destination account.
// override	specifies whether your setting will override the system's natural action.
// For example, if your action is "exercise" and the option is not in-the-money, by natural action the option would not exercise.
// If you have override set to "yes" the natural action would be overridden	and the out-of-the money option would be exercised.
// Values: 0 = no, 1 = yes.
// manualOrderTime isthe manual order time.
// customerAccount is the customer account.
// professionalCustomer:bool - professional customer.
func (client *EClient) ExerciseOptions(reqID int64, contract *Contract, exerciseAction int, exerciseQuantity int, account string, override int, manualOrderTime string, customerAccount string, professionalCustomer bool) {
	c := client.ready.Load()
	if c.useProtoBuf(EXERCISE_OPTIONS) {
		c.exerciseOptionsProtoBuf(createExerciseOptionsRequestProto(reqID, contract, int64(exerciseAction), int64(exerciseQuantity), account, override != 0, manualOrderTime, customerAccount, professionalCustomer))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_TRADING_CLASS && (contract.TradingClass != "" || contract.ConID > 0) {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support conId, multiplier, tradingClass parameter in exerciseOptions.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_MANUAL_ORDER_TIME_EXERCISE_OPTIONS && manualOrderTime != "" {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support manual order time parameter in exerciseOptions.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_CUSTOMER_ACCOUNT && customerAccount != "" {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support customer account parameter in exerciseOptions.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_PROFESSIONAL_CUSTOMER && professionalCustomer {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support professional customer parameter in exerciseOptions.", "")
		return
	}

	const VERSION = 2

	me := c.newMsgEncoder(17)

	me.encodeMsgID(EXERCISE_OPTIONS)

	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	// send contract fields
	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeInt64(contract.ConID)
	}

	me.encodeString(contract.Symbol)
	me.encodeString(contract.SecType)
	me.encodeString(contract.LastTradeDateOrContractMonth)
	me.encodeFloatMax(contract.Strike)
	me.encodeString(contract.Right)
	me.encodeString(contract.Multiplier)
	me.encodeString(contract.Exchange)
	me.encodeString(contract.Currency)
	me.encodeString(contract.LocalSymbol)

	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeString(contract.TradingClass)
	}

	me.encodeInt(exerciseAction)
	me.encodeInt(exerciseQuantity)
	me.encodeString(account)
	me.encodeInt(override)

	if c.serverVersion >= MIN_SERVER_VER_MANUAL_ORDER_TIME_EXERCISE_OPTIONS {
		me.encodeString(manualOrderTime)
	}

	if c.serverVersion >= MIN_SERVER_VER_CUSTOMER_ACCOUNT {
		me.encodeString(customerAccount)
	}

	if c.serverVersion >= MIN_SERVER_VER_PROFESSIONAL_CUSTOMER {
		me.encodeBool(professionalCustomer)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) exerciseOptionsProtoBuf(exerciseOptionsRequestProto *protobuf.ExerciseOptionsRequest) {

	orderID := NO_VALID_ID
	if exerciseOptionsRequestProto.OrderId != nil {
		orderID = int64(*exerciseOptionsRequestProto.OrderId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(orderID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(17)

	me.encodeMsgID(EXERCISE_OPTIONS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(exerciseOptionsRequestProto)
	if err != nil {
		c.wrapper.Error(orderID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Orders
// 	##########################################################################

// PlaceOrder places an order.
// The order status will be returned by the orderStatus event.
// The order id must specify a unique value. When the order status returns, it will be identified by this tag.
// This tag is also used when canceling the order.
// contract contains a description of the contract which is being traded.
// order contains the details of the traded order.
func (client *EClient) PlaceOrder(orderID int64, contract *Contract, order *Order) {
	c := client.ready.Load()
	if c.useProtoBuf(PLACE_ORDER) {
		placeOrderRequestProto, err := createPlaceOrderRequestProto(orderID, contract, order)
		if err != nil {
			c.wrapper.Error(orderID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		}
		c.placeOrderProtoBuf(placeOrderRequestProto)
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(orderID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_DELTA_NEUTRAL && contract.DeltaNeutralContract != nil {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support delta-neutral orders.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_SCALE_ORDERS2 && order.ScaleSubsLevelSize != UNSET_INT {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support Subsequent Level Size for Scale orders.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_ALGO_ORDERS && order.AlgoStrategy != "" {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support algo orders.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_NOT_HELD && order.NotHeld {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support notHeld parameter.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_SEC_ID_TYPE && (contract.SecType != "" || contract.SecID != "") {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support secIdType and secId parameters.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_PLACE_ORDER_CONID && contract.ConID != UNSET_INT && contract.ConID > 0 {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support conId parameter.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_SSHORTX && order.ExemptCode != -1 {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support exemptCode parameter.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_SSHORTX {
		for _, comboLeg := range contract.ComboLegs {
			if comboLeg.ExemptCode != -1 {
				c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support exemptCode parameter.", "")
				return
			}
		}
	}

	if c.serverVersion < MIN_SERVER_VER_HEDGE_ORDERS && order.HedgeType != "" {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support hedge orders.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_OPT_OUT_SMART_ROUTING && order.OptOutSmartRouting {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support optOutSmartRouting parameter.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_DELTA_NEUTRAL_CONID {
		if order.DeltaNeutralConID > 0 || order.DeltaNeutralSettlingFirm != "" || order.DeltaNeutralClearingAccount != "" || order.DeltaNeutralClearingIntent != "" {
			c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support deltaNeutral parameters: ConId, SettlingFirm, ClearingAccount, ClearingIntent.", "")
			return
		}
	}

	if c.serverVersion < MIN_SERVER_VER_DELTA_NEUTRAL_OPEN_CLOSE {
		if order.DeltaNeutralOpenClose != "" ||
			order.DeltaNeutralShortSale ||
			order.DeltaNeutralShortSaleSlot > 0 ||
			order.DeltaNeutralDesignatedLocation != "" {
			c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support deltaNeutral parameters: OpenClose, ShortSale, ShortSaleSlot, DesignatedLocation.", "")
			return
		}
	}

	if c.serverVersion < MIN_SERVER_VER_SCALE_ORDERS3 {
		if (order.ScalePriceIncrement > 0 && order.ScalePriceIncrement != UNSET_FLOAT) &&
			(order.ScalePriceAdjustValue != UNSET_FLOAT ||
				order.ScalePriceAdjustInterval != UNSET_INT ||
				order.ScaleProfitOffset != UNSET_FLOAT ||
				order.ScaleAutoReset ||
				order.ScaleInitPosition != UNSET_INT ||
				order.ScaleInitFillQty != UNSET_INT ||
				order.ScaleRandomPercent) {
			c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+
				" It does not support Scale order parameters: PriceAdjustValue, PriceAdjustInterval, "+
				"ProfitOffset, AutoReset, InitPosition, InitFillQty and RandomPercent.", "")
			return
		}
	}

	if c.serverVersion < MIN_SERVER_VER_ORDER_COMBO_LEGS_PRICE && contract.SecType == "BAG" {
		for _, orderComboLeg := range order.OrderComboLegs {
			if orderComboLeg.Price != UNSET_FLOAT {
				c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support per-leg prices for order combo legs.", "")
				return
			}

		}
	}
	if c.serverVersion < MIN_SERVER_VER_TRAILING_PERCENT && order.TrailingPercent != UNSET_FLOAT {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support trailing percent parameter.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_TRADING_CLASS && contract.TradingClass != "" {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support tradingClass parameter in placeOrder.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_SCALE_TABLE &&
		(order.ScaleTable != "" || order.ActiveStartTime != "" || order.ActiveStopTime != "") {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support scaleTable, activeStartTime and activeStopTime parameters.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_ALGO_ID && order.AlgoID != "" {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support algoId parameter.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_ORDER_SOLICITED && order.Solicited {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support order solicited parameter.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_MODELS_SUPPORT && order.ModelCode != "" {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support model code parameter.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_EXT_OPERATOR && order.ExtOperator != "" {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support ext operator parameter", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_SOFT_DOLLAR_TIER && (order.SoftDollarTier.Name != "" || order.SoftDollarTier.Value != "") {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support soft dollar tier", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_CASH_QTY && order.CashQty != UNSET_FLOAT {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support cash quantity parameter", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_DECISION_MAKER && (order.Mifid2DecisionMaker != "" || order.Mifid2DecisionAlgo != "") {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support MIFID II decision maker parameters", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_MIFID_EXECUTION && (order.Mifid2ExecutionTrader != "" || order.Mifid2ExecutionAlgo != "") {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support MIFID II execution parameters", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_AUTO_PRICE_FOR_HEDGE && order.DontUseAutoPriceForHedge {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support dontUseAutoPriceForHedge parameter", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_ORDER_CONTAINER && order.IsOmsContainer {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support oms container parameter", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_PRICE_MGMT_ALGO && order.UsePriceMgmtAlgo != USE_PRICE_MGMT_ALGO_DEFAULT {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support Use price management algo requests", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_DURATION && order.Duration != UNSET_INT {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support duration attribute", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_POST_TO_ATS && order.PostToAts != UNSET_INT {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support postToAts attribute", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_AUTO_CANCEL_PARENT && order.AutoCancelParent {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support autoCancelParent attribute", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_ADVANCED_ORDER_REJECT && order.AdvancedErrorOverride != "" {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support advanced error override attribute", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_PEGBEST_PEGMID_OFFSETS {
		if order.MinTradeQty != UNSET_INT ||
			order.MinCompeteSize != UNSET_INT ||
			order.CompeteAgainstBestOffset != UNSET_FLOAT ||
			order.MidOffsetAtWhole != UNSET_FLOAT ||
			order.MidOffsetAtHalf != UNSET_FLOAT {
			c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+
				" It does not support PEG BEST / PEG MID order parameters: minTradeQty, minCompeteSize, "+
				"competeAgainstBestOffset, midOffsetAtWhole and midOffsetAtHalf.", "")
			return
		}
	}

	if c.serverVersion < MIN_SERVER_VER_CUSTOMER_ACCOUNT && order.CustomerAccount != "" {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support customer account parameter", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_PROFESSIONAL_CUSTOMER && order.ProfessionalCustomer {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support professional customer parameter", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_INCLUDE_OVERNIGHT && order.IncludeOvernight {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support include overnight parameter", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_CME_TAGGING_FIELDS && order.ManualOrderIndicator != UNSET_INT {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support manual indicator parameter", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_IMBALANCE_ONLY && order.ImbalanceOnly {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support imbalance only parameter", "")
		return
	}

	var VERSION int
	if c.serverVersion < MIN_SERVER_VER_NOT_HELD {
		VERSION = 27
	} else {
		VERSION = 45
	}

	// send place order msg
	me := c.newMsgEncoder(150)

	me.encodeMsgID(PLACE_ORDER)

	if c.serverVersion < MIN_SERVER_VER_ORDER_CONTAINER {
		me.encodeInt(VERSION)
	}

	me.encodeInt64(orderID)

	// send contract fields
	if c.serverVersion >= MIN_SERVER_VER_PLACE_ORDER_CONID {
		me.encodeInt64(contract.ConID)
	}
	me.encodeString(contract.Symbol)
	me.encodeString(contract.SecType)
	me.encodeString(contract.LastTradeDateOrContractMonth)
	me.encodeFloatMax(contract.Strike)
	me.encodeString(contract.Right)
	me.encodeString(contract.Multiplier) // srv v15 and above
	me.encodeString(contract.Exchange)
	me.encodeString(contract.PrimaryExchange) // srv v14 and above
	me.encodeString(contract.Currency)
	me.encodeString(contract.LocalSymbol) // srv v2 and above

	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeString(contract.TradingClass)
	}

	if c.serverVersion >= MIN_SERVER_VER_SEC_ID_TYPE {
		me.encodeString(contract.SecIDType)
		me.encodeString(contract.SecID)
	}

	// send main order fields
	me.encodeString(order.Action)

	if c.serverVersion >= MIN_SERVER_VER_FRACTIONAL_POSITIONS {
		me.encodeDecimal(order.TotalQuantity)
	} else {
		me.encodeInt64(order.TotalQuantity.Int())
	}

	me.encodeString(order.OrderType)

	if c.serverVersion < MIN_SERVER_VER_ORDER_COMBO_LEGS_PRICE {
		if order.LmtPrice != UNSET_FLOAT {
			me.encodeFloat64(order.LmtPrice)
		} else {
			me.encodeFloat64(0)
		}
	} else {
		me.encodeFloatMax(order.LmtPrice)
	}

	if c.serverVersion < MIN_SERVER_VER_TRAILING_PERCENT {
		if order.AuxPrice != UNSET_FLOAT {
			me.encodeFloat64(order.AuxPrice)
		} else {
			me.encodeFloat64(0)
		}
	} else {
		me.encodeFloatMax(order.AuxPrice)
	}

	// send extended order fields
	me.encodeString(order.TIF)
	me.encodeString(order.OCAGroup)
	me.encodeString(order.Account)
	me.encodeString(order.OpenClose)
	me.encodeInt64(order.Origin)
	me.encodeString(order.OrderRef)
	me.encodeBool(order.Transmit)
	me.encodeInt64(order.ParentID) // srv v4 and above

	me.encodeBool(order.BlockOrder)   // srv v5 and above
	me.encodeBool(order.SweepToFill)  // srv v5 and above
	me.encodeInt64(order.DisplaySize) // srv v5 and above
	me.encodeInt64(order.TriggerMethod)
	// srv v5 and above
	me.encodeBool(order.OutsideRTH)
	// srv v5 and above
	me.encodeBool(order.Hidden) // srv v7 and above

	// Send combo legs for BAG requests (srv v8 and above)
	if contract.SecType == "BAG" {
		comboLegsCount := len(contract.ComboLegs)
		me.encodeInt(comboLegsCount)
		for _, comboLeg := range contract.ComboLegs {
			me.encodeInt64(comboLeg.ConID)
			me.encodeInt64(comboLeg.Ratio)
			me.encodeString(comboLeg.Action)
			me.encodeString(comboLeg.Exchange)
			me.encodeInt64(comboLeg.OpenClose)

			me.encodeInt64(comboLeg.ShortSaleSlot)       // srv v35 and above
			me.encodeString(comboLeg.DesignatedLocation) // srv v35 and above
			if c.serverVersion >= MIN_SERVER_VER_SSHORTX_OLD {
				me.encodeInt64(comboLeg.ExemptCode)
			}
		}
	}

	// Send order combo legs for BAG requests
	if c.serverVersion >= MIN_SERVER_VER_ORDER_COMBO_LEGS_PRICE && contract.SecType == "BAG" {
		orderComboLegsCount := len(order.OrderComboLegs)
		me.encodeInt(orderComboLegsCount)
		for _, orderComboLeg := range order.OrderComboLegs {
			me.encodeFloatMax(orderComboLeg.Price)
		}
	}

	if c.serverVersion >= MIN_SERVER_VER_SMART_COMBO_ROUTING_PARAMS && contract.SecType == "BAG" {
		smartComboRoutingParamsCount := len(order.SmartComboRoutingParams)
		me.encodeInt(smartComboRoutingParamsCount)
		for _, tv := range order.SmartComboRoutingParams {
			me.encodeString(tv.Tag)
			me.encodeString(tv.Value)
		}
	}

	//  Send the shares allocation.
	//
	//  This specifies the number of order shares allocated to each Financial
	//  Advisor managed account. The format of the allocation string is as
	//  follows:
	//                       <account_code1>/<number_shares1>,<account_code2>/<number_shares2>,...N
	//  E.g.
	//               To allocate 20 shares of a 100 share order to account 'U101' and the
	//       residual 80 to account 'U203' enter the following share allocation string:
	//       #          U101/20,U203/80

	// send deprecated sharesAllocation field
	me.encodeString("")

	me.encodeFloat64(order.DiscretionaryAmt) //srv v10 and above
	me.encodeString(order.GoodAfterTime)     //srv v11 and above
	me.encodeString(order.GoodTillDate)      //srv v12 and above

	me.encodeString(order.FAGroup)      //srv v13 and above
	me.encodeString(order.FAMethod)     //srv v13 and above
	me.encodeString(order.FAPercentage) //srv v13 and above

	if c.serverVersion < MIN_SERVER_VER_FA_PROFILE_DESUPPORT {
		me.encodeString("") // send deprecated faProfile field
	}

	if c.serverVersion >= MIN_SERVER_VER_MODELS_SUPPORT {
		me.encodeString(order.ModelCode)
	}

	// institutional short saleslot data (srv v18 and above)
	me.encodeInt64(order.ShortSaleSlot)       // 0 for retail, 1 or 2 for institutions
	me.encodeString(order.DesignatedLocation) // populate only when shortSaleSlot = 2.

	if c.serverVersion >= MIN_SERVER_VER_SSHORTX_OLD {
		me.encodeInt64(order.ExemptCode)
	}

	// srv v19 and above fields
	me.encodeInt64(order.OCAType)

	me.encodeString(order.Rule80A)
	me.encodeString(order.SettlingFirm)
	me.encodeBool(order.AllOrNone)
	me.encodeIntMax(order.MinQty)
	me.encodeFloatMax(order.PercentOffset)
	me.encodeBool(false) // send deprecated order.ETradeOnly
	me.encodeBool(false) // send deprecated order.FirmQuoteOnly
	me.encodeFloatMax(UNSET_FLOAT)
	me.encodeInt64(order.AuctionStrategy) // AUCTION_MATCH, AUCTION_IMPROVEMENT, AUCTION_TRANSPARENT
	me.encodeFloatMax(order.StartingPrice)
	me.encodeFloatMax(order.StockRefPrice)
	me.encodeFloatMax(order.Delta)
	me.encodeFloatMax(order.StockRangeLower)
	me.encodeFloatMax(order.StockRangeUpper)

	me.encodeBool(order.OverridePercentageConstraints) // srv v22 and above

	// Volatility orders (srv v26 and above)
	me.encodeFloatMax(order.Volatility)
	me.encodeIntMax(order.VolatilityType)
	me.encodeString(order.DeltaNeutralOrderType)  // srv v28 and above
	me.encodeFloatMax(order.DeltaNeutralAuxPrice) // srv v28 and above

	if c.serverVersion >= MIN_SERVER_VER_DELTA_NEUTRAL_CONID && order.DeltaNeutralOrderType != "" {
		me.encodeInt64(order.DeltaNeutralConID)
		me.encodeString(order.DeltaNeutralSettlingFirm)
		me.encodeString(order.DeltaNeutralClearingAccount)
		me.encodeString(order.DeltaNeutralClearingIntent)
	}

	if c.serverVersion >= MIN_SERVER_VER_DELTA_NEUTRAL_OPEN_CLOSE && order.DeltaNeutralOrderType != "" {
		me.encodeString(order.DeltaNeutralOpenClose)
		me.encodeBool(order.DeltaNeutralShortSale)
		me.encodeInt64(order.DeltaNeutralShortSaleSlot)
		me.encodeString(order.DeltaNeutralDesignatedLocation)
	}

	me.encodeBool(order.ContinuousUpdate)

	me.encodeIntMax(order.ReferencePriceType)

	me.encodeFloatMax(order.TrailStopPrice) // srv v30 and above

	if c.serverVersion >= MIN_SERVER_VER_TRAILING_PERCENT {
		me.encodeFloatMax(order.TrailingPercent)
	}

	// scale orders
	if c.serverVersion >= MIN_SERVER_VER_SCALE_ORDERS2 {
		me.encodeIntMax(order.ScaleInitLevelSize)
		me.encodeIntMax(order.ScaleSubsLevelSize)
	} else {
		// srv v35 and above
		me.encodeString("")                       // for not supported scaleNumComponents
		me.encodeIntMax(order.ScaleInitLevelSize) // for scaleComponentSize
	}

	me.encodeFloatMax(order.ScalePriceIncrement)

	if c.serverVersion >= MIN_SERVER_VER_SCALE_ORDERS3 && order.ScalePriceIncrement != UNSET_FLOAT && order.ScalePriceIncrement > 0.0 {
		me.encodeFloatMax(order.ScalePriceAdjustValue)
		me.encodeIntMax(order.ScalePriceAdjustInterval)
		me.encodeFloatMax(order.ScaleProfitOffset)
		me.encodeBool(order.ScaleAutoReset)
		me.encodeIntMax(order.ScaleInitPosition)
		me.encodeIntMax(order.ScaleInitFillQty)
		me.encodeBool(order.ScaleRandomPercent)
	}

	if c.serverVersion >= MIN_SERVER_VER_SCALE_TABLE {
		me.encodeString(order.ScaleTable)
		me.encodeString(order.ActiveStartTime)
		me.encodeString(order.ActiveStopTime)
	}

	// hedge orders
	if c.serverVersion >= MIN_SERVER_VER_HEDGE_ORDERS {
		me.encodeString(order.HedgeType)
		if order.HedgeType != "" {
			me.encodeString(order.HedgeParam)
		}
	}

	if c.serverVersion >= MIN_SERVER_VER_OPT_OUT_SMART_ROUTING {
		me.encodeBool(order.OptOutSmartRouting)
	}

	if c.serverVersion >= MIN_SERVER_VER_PTA_ORDERS {
		me.encodeString(order.ClearingAccount)
		me.encodeString(order.ClearingIntent)
	}

	if c.serverVersion >= MIN_SERVER_VER_NOT_HELD {
		me.encodeBool(order.NotHeld)
	}

	if c.serverVersion >= MIN_SERVER_VER_DELTA_NEUTRAL {
		if contract.DeltaNeutralContract != nil {
			me.encodeBool(true)
			me.encodeInt64(contract.DeltaNeutralContract.ConID)
			me.encodeFloat64(contract.DeltaNeutralContract.Delta)
			me.encodeFloat64(contract.DeltaNeutralContract.Price)
		} else {
			me.encodeBool(false)
		}
	}

	if c.serverVersion >= MIN_SERVER_VER_ALGO_ORDERS {
		me.encodeString(order.AlgoStrategy)

		if order.AlgoStrategy != "" {
			algoParamsCount := len(order.AlgoParams)
			me.encodeInt(algoParamsCount)
			for _, tv := range order.AlgoParams {
				me.encodeString(tv.Tag)
				me.encodeString(tv.Value)
			}
		}
	}

	if c.serverVersion >= MIN_SERVER_VER_ALGO_ID {
		me.encodeString(order.AlgoID)
	}

	me.encodeBool(order.WhatIf) // srv v36 and above

	// send miscOptions parameter
	if c.serverVersion >= MIN_SERVER_VER_LINKING {
		me.encodeTagValues(order.OrderMiscOptions)
	}

	if c.serverVersion >= MIN_SERVER_VER_ORDER_SOLICITED {
		me.encodeBool(order.Solicited)
	}

	if c.serverVersion >= MIN_SERVER_VER_RANDOMIZE_SIZE_AND_PRICE {
		me.encodeBool(order.RandomizeSize)
		me.encodeBool(order.RandomizePrice)
	}

	if c.serverVersion >= MIN_SERVER_VER_PEGGED_TO_BENCHMARK {
		if order.OrderType == "PEG BENCH" {
			me.encodeInt64(order.ReferenceContractID)
			me.encodeBool(order.IsPeggedChangeAmountDecrease)
			me.encodeFloat64(order.PeggedChangeAmount)
			me.encodeFloat64(order.ReferenceChangeAmount)
			me.encodeString(order.ReferenceExchangeID)
		}

		orderConditionsCount := len(order.Conditions)
		me.encodeInt(orderConditionsCount)
		for _, cond := range order.Conditions {
			me.encodeInt64(cond.Type())
			me.encodeFields(cond.makeFields()...)
		}

		if orderConditionsCount > 0 {
			me.encodeBool(order.ConditionsIgnoreRth)
			me.encodeBool(order.ConditionsCancelOrder)
		}

		me.encodeString(order.AdjustedOrderType)
		me.encodeFloat64(order.TriggerPrice)
		me.encodeFloat64(order.LmtPriceOffset)
		me.encodeFloat64(order.AdjustedStopPrice)
		me.encodeFloat64(order.AdjustedStopLimitPrice)
		me.encodeFloat64(order.AdjustedTrailingAmount)
		me.encodeInt64(order.AdjustableTrailingUnit)
	}
	if c.serverVersion >= MIN_SERVER_VER_EXT_OPERATOR {
		me.encodeString(order.ExtOperator)
	}

	if c.serverVersion >= MIN_SERVER_VER_SOFT_DOLLAR_TIER {
		me.encodeString(order.SoftDollarTier.Name)
		me.encodeString(order.SoftDollarTier.Value)
	}

	if c.serverVersion >= MIN_SERVER_VER_CASH_QTY {
		me.encodeFloatMax(order.CashQty)
	}

	if c.serverVersion >= MIN_SERVER_VER_DECISION_MAKER {
		me.encodeString(order.Mifid2DecisionMaker)
		me.encodeString(order.Mifid2DecisionAlgo)
	}

	if c.serverVersion >= MIN_SERVER_VER_MIFID_EXECUTION {
		me.encodeString(order.Mifid2ExecutionTrader)
		me.encodeString(order.Mifid2ExecutionAlgo)
	}

	if c.serverVersion >= MIN_SERVER_VER_AUTO_PRICE_FOR_HEDGE {
		me.encodeBool(order.DontUseAutoPriceForHedge)
	}

	if c.serverVersion >= MIN_SERVER_VER_ORDER_CONTAINER {
		me.encodeBool(order.IsOmsContainer)
	}

	if c.serverVersion >= MIN_SERVER_VER_D_PEG_ORDERS {
		me.encodeBool(order.DiscretionaryUpToLimitPrice)
	}

	if c.serverVersion >= MIN_SERVER_VER_PRICE_MGMT_ALGO {
		me.encodeIntMax(order.UsePriceMgmtAlgo)
	}

	if c.serverVersion >= MIN_SERVER_VER_DURATION {
		me.encodeInt64(order.Duration)
	}

	if c.serverVersion >= MIN_SERVER_VER_POST_TO_ATS {
		me.encodeInt64(order.PostToAts)
	}

	if c.serverVersion >= MIN_SERVER_VER_AUTO_CANCEL_PARENT {
		me.encodeBool(order.AutoCancelParent)
	}

	if c.serverVersion >= MIN_SERVER_VER_ADVANCED_ORDER_REJECT {
		me.encodeString(order.AdvancedErrorOverride)
	}

	if c.serverVersion >= MIN_SERVER_VER_MANUAL_ORDER_TIME {
		me.encodeString(order.ManualOrderTime)
	}

	if c.serverVersion >= MIN_SERVER_VER_PEGBEST_PEGMID_OFFSETS {
		var sendMidOffsets bool
		if contract.Exchange == "IBKRATS" {
			me.encodeIntMax(order.MinTradeQty)
		}
		switch order.OrderType {
		case "PEG BEST":
			me.encodeIntMax(order.MinCompeteSize)
			me.encodeFloatMax(order.CompeteAgainstBestOffset)
			if order.CompeteAgainstBestOffset == COMPETE_AGAINST_BEST_OFFSET_UP_TO_MID {
				sendMidOffsets = true
			}
		case "PEG MID":
			sendMidOffsets = true
		}
		if sendMidOffsets {
			me.encodeFloatMax(order.MidOffsetAtWhole)
			me.encodeFloatMax(order.MidOffsetAtHalf)
		}
	}

	if c.serverVersion >= MIN_SERVER_VER_CUSTOMER_ACCOUNT {
		me.encodeString(order.CustomerAccount)
	}

	if c.serverVersion >= MIN_SERVER_VER_PROFESSIONAL_CUSTOMER {
		me.encodeBool(order.ProfessionalCustomer)
	}

	if c.serverVersion >= MIN_SERVER_VER_RFQ_FIELDS && c.serverVersion < MIN_SERVER_VER_UNDO_RFQ_FIELDS {
		me.encodeString("")
		me.encodeInt64(UNSET_INT)
	}

	if c.serverVersion >= MIN_SERVER_VER_INCLUDE_OVERNIGHT {
		me.encodeBool(order.IncludeOvernight)
	}

	if c.serverVersion >= MIN_SERVER_VER_CME_TAGGING_FIELDS {
		me.encodeInt64(order.ManualOrderIndicator)
	}

	if c.serverVersion >= MIN_SERVER_VER_IMBALANCE_ONLY {
		me.encodeBool(order.ImbalanceOnly)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) placeOrderProtoBuf(placeOrderRequestProto *protobuf.PlaceOrderRequest) {

	orderID := NO_VALID_ID
	if placeOrderRequestProto.OrderId != nil {
		orderID = int64(*placeOrderRequestProto.OrderId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(orderID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if placeOrderRequestProto.Order != nil {
		wrongParam := c.validateOrderParameters(placeOrderRequestProto.Order)
		if wrongParam != "" {
			c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code,
				UPDATE_TWS.Msg+" The following order parameter is not supported by your TWS version - "+wrongParam, "")
			return
		}
	}

	if placeOrderRequestProto.AttachedOrders != nil {
		wrongParam := c.validateAttachedOrdersParameters(placeOrderRequestProto.AttachedOrders)
		if wrongParam != "" {
			c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code,
				UPDATE_TWS.Msg+" The following attached orders parameter is not supported by your TWS version - "+wrongParam, "")
			return
		}
	}

	me := c.newMsgEncoder(160)

	me.encodeMsgID(PLACE_ORDER + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(placeOrderRequestProto)
	if err != nil {
		c.wrapper.Error(orderID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

func (c *clientSession) validateOrderParameters(order *protobuf.Order) string {
	if c.serverVersion < MIN_SERVER_VER_ADDITIONAL_ORDER_PARAMS_1 {
		if order.Deactivate != nil {
			return "deactivate"
		}

		if order.PostOnly != nil {
			return "postOnly"
		}

		if order.AllowPreOpen != nil {
			return "allowPreOpen"
		}

		if order.IgnoreOpenAuction != nil {
			return "ignoreOpenAuction"
		}
	}

	if c.serverVersion < MIN_SERVER_VER_ADDITIONAL_ORDER_PARAMS_2 {
		if order.RouteMarketableToBbo != nil {
			return "routeMarketableToBbo"
		}

		if order.SeekPriceImprovement != nil {
			return "seekPriceImprovement"
		}

		if order.WhatIfType != nil {
			return "whatIfType"
		}
	}

	if c.serverVersion < MIN_SERVER_VER_HEDGE_MAX_SIZE {
		if order.HedgeMaxSize != nil {
			return "hedgeMaxSize"
		}
	}

	if c.serverVersion < UNIFIED_VERSION_COND_ORDER_WITH_OVERNIGHT_PARAM {
		if order.ConditionsIncludeOvernight != nil { //nolint:staticcheck // deprecated since API 1053.01, still supported by the official clients
			return "conditionsIncludeOvernight"
		}
	}
	if c.serverVersion < UNIFIED_VERSION_EARLY_SESSION {
		if order.IncludeEarly != nil {
			return "includeEarly"
		}
		if order.ConditionsIncludeEarly != nil {
			return "conditionsIncludeEarly"
		}
	}
	return ""
}

func (c *clientSession) validateAttachedOrdersParameters(attachedOrders *protobuf.AttachedOrders) string {
	if c.serverVersion < MIN_SERVER_VER_ATTACHED_ORDERS {
		if attachedOrders.SlOrderId != nil {
			return "slOrderId"
		}
		if attachedOrders.SlOrderType != nil {
			return "slOrderType"
		}
		if attachedOrders.PtOrderId != nil {
			return "ptOrderId"
		}
		if attachedOrders.PtOrderType != nil {
			return "ptOrderType"
		}
	}
	return ""
}

// CancelOrder cancel an order by orderId.
// It can only be used to cancel an order that was placed originally by a client with the same client ID
func (client *EClient) CancelOrder(orderID int64, orderCancel OrderCancel) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_ORDER) {
		c.cancelOrderProtoBuf(createCancelOrderRequestProto(orderID, &orderCancel))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(orderID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_MANUAL_ORDER_TIME && orderCancel.ManualOrderCancelTime != "" {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support manual order cancel time attribute.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_CME_TAGGING_FIELDS && (orderCancel.ExtOperator != "" || orderCancel.ManualOrderIndicator != UNSET_INT) {
		c.wrapper.Error(orderID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support ext operator and manual order indicator parameters.", "")
	}

	const VERSION = 1

	me := c.newMsgEncoder(9)

	me.encodeMsgID(CANCEL_ORDER)

	if c.serverVersion < MIN_SERVER_VER_CME_TAGGING_FIELDS {
		me.encodeInt(VERSION)
	}

	me.encodeInt64(orderID)

	if c.serverVersion >= MIN_SERVER_VER_MANUAL_ORDER_TIME {
		me.encodeString(orderCancel.ManualOrderCancelTime)
	}

	if c.serverVersion >= MIN_SERVER_VER_RFQ_FIELDS && c.serverVersion < MIN_SERVER_VER_UNDO_RFQ_FIELDS {
		me.encodeString("")
		me.encodeString("")
		me.encodeInt64(UNSET_INT)
	}

	if c.serverVersion >= MIN_SERVER_VER_CME_TAGGING_FIELDS {
		me.encodeString(orderCancel.ExtOperator)
		me.encodeInt64(orderCancel.ManualOrderIndicator)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelOrderProtoBuf(cancelOrderRequestProto *protobuf.CancelOrderRequest) {

	orderID := NO_VALID_ID
	if cancelOrderRequestProto.OrderId != nil {
		orderID = int64(*cancelOrderRequestProto.OrderId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(orderID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(9)

	me.encodeMsgID(CANCEL_ORDER + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelOrderRequestProto)
	if err != nil {
		c.wrapper.Error(orderID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelOrderAsync cancel an order by orderId.
// ReqOpenOrders requests the open orders that were placed from this client.
// Each open order will be fed back through the openOrder() and orderStatus() functions on the EWrapper.
// The client with a clientId of 0 will also receive the TWS-owned open orders.
// These orders will be associated with the client and a new orderId will be generated.
// This association will persist over multiple API and TWS sessions.
func (client *EClient) ReqOpenOrders() {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_OPEN_ORDERS) {
		c.reqOpenOrdersProtoBuf(createOpenOrdersRequestProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_OPEN_ORDERS)
	me.encodeInt(VERSION)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqOpenOrdersProtoBuf(openOrdersRequestProto *protobuf.OpenOrdersRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_OPEN_ORDERS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(openOrdersRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqAutoOpenOrders requests that newly created TWS orders be implicitly associated with the client.
// When a new TWS order is created, the order will be associated with the client, and fed back through the openOrder() and orderStatus() functions on the EWrapper.
// This request can only be made from a client with clientId of 0.
// if autoBind is set to TRUE, newly created TWS orders will be implicitly associated with the client.
// If set to FALSE, no association will be made.
func (client *EClient) ReqAutoOpenOrders(autoBind bool) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_AUTO_OPEN_ORDERS) {
		c.reqAutoOpenOrdersProtoBuf(createAutoOpenOrdersRequestProto(autoBind))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_AUTO_OPEN_ORDERS)
	me.encodeInt(VERSION)
	me.encodeBool(autoBind)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqAutoOpenOrdersProtoBuf(autoOpenOrdersRequestProto *protobuf.AutoOpenOrdersRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_AUTO_OPEN_ORDERS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(autoOpenOrdersRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqAllOpenOrders request the open orders placed from all clients and also from TWS.
// Each open order will be fed back through the openOrder() and orderStatus() functions on the EWrapper.
// No association is made between the returned orders and the requesting client.
func (client *EClient) ReqAllOpenOrders() {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_ALL_OPEN_ORDERS) {
		c.reqAllOpenOrdersProtoBuf(createAllOpenOrdersRequestProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_ALL_OPEN_ORDERS)
	me.encodeInt(VERSION)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqAllOpenOrdersProtoBuf(allOpenOrdersRequestProto *protobuf.AllOpenOrdersRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_ALL_OPEN_ORDERS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(allOpenOrdersRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqGlobalCancel cancels all open orders globally. It cancels both API and TWS open orders.
func (client *EClient) ReqGlobalCancel(orderCancel OrderCancel) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_GLOBAL_CANCEL) {
		c.reqGlobalCancelProtoBuf(createGlobalCancelRequestProto(&orderCancel))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_CME_TAGGING_FIELDS && (orderCancel.ExtOperator != "" || orderCancel.ManualOrderIndicator != UNSET_INT) {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support ext operator and manual order indicator parameters.", "")
	}

	const VERSION = 1

	me := c.newMsgEncoder(4)

	me.encodeMsgID(REQ_GLOBAL_CANCEL)

	if c.serverVersion < MIN_SERVER_VER_CME_TAGGING_FIELDS {
		me.encodeInt(VERSION)
	}

	if c.serverVersion >= MIN_SERVER_VER_CME_TAGGING_FIELDS {
		me.encodeString(orderCancel.ExtOperator)
		me.encodeInt64(orderCancel.ManualOrderIndicator)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqGlobalCancelProtoBuf(globalCancelRequestProto *protobuf.GlobalCancelRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(4)

	me.encodeMsgID(REQ_GLOBAL_CANCEL + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(globalCancelRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqIDs request from TWS the next valid ID that can be used when placing an order.
// After calling this function, the nextValidId() event will be triggered, and the id returned is that next valid ID.
// That ID will reflect any autobinding that has occurred (which generates new IDs and increments the next valid ID therein).
// numIds is depreceted
func (client *EClient) ReqIDs(numIds int64) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_IDS) {
		c.reqIdsProtoBuf(createIdsRequestProto(numIds))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_IDS)
	me.encodeInt(VERSION)
	me.encodeInt64(numIds)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqIdsProtoBuf(idsRequestProto *protobuf.IdsRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_IDS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(idsRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Account and Portfolio
// 	##########################################################################

// ReqAccountUpdates will start getting account values, portfolio, and last update time information.
// it is returned via EWrapper.updateAccountValue(), EWrapperi.updatePortfolio() and Wrapper.updateAccountTime().
func (client *EClient) ReqAccountUpdates(subscribe bool, accountName string) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_ACCT_DATA) {
		c.reqAccountUpdatesProtoBuf(createAccountDataRequestProto(subscribe, accountName))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 2

	me := c.newMsgEncoder(4)

	me.encodeMsgID(REQ_ACCT_DATA)
	me.encodeInt(VERSION)
	me.encodeBool(subscribe) // TRUE = subscribe, FALSE = unsubscribe.

	// Send the account code. This will only be used for FA clients
	me.encodeString(accountName) // srv v9 and above

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqAccountUpdatesProtoBuf(accountDataRequestProto *protobuf.AccountDataRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(4)

	me.encodeMsgID(REQ_ACCT_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(accountDataRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqAccountSummary request and keep up to date the data that appears.
// on the TWS Account Window Summary tab. The data is returned by accountSummary().
// This request is designed for an FA managed account but can be used for any multi-account structure.
// reqId is the ID of the data request. it Ensures that responses are matched to requests If several requests are in process.
// groupName sets to All to return account summary data for all accounts, or set to a specific Advisor Account Group name that has
// already been created in TWS Global Configuration.
// tags:str - A comma-separated list of account tags.  Available tags are:
//
//	accountountType
//	NetLiquidation,
//	TotalCashValue - Total cash including futures pnl
//	SettledCash - For cash accounts, this is the same as
//	TotalCashValue
//	AccruedCash - Net accrued interest
//	BuyingPower - The maximum dollar value of securities that you can buy without depositing additional equity
//	EquityWithLoanValue - Cash + stocks + bonds + mutual funds
//	PreviousDayEquityWithLoanValue,
//	GrossPositionValue - The sum of the absolute value of all stock and equity option positions
//	RegTEquity,
//	RegTMargin,
//	SMA - Special Memorandum Account
//	InitMarginReq,
//	MaintMarginReq,
//	AvailableFunds,
//	ExcessLiquidity,
//	Cushion - Excess liquidity as a percentage of net liquidation value
//	FullInitMarginReq,
//	FullMaintMarginReq,
//	FullAvailableFunds,
//	FullExcessLiquidity,
//	LookAheadNextChange - Time when look-ahead values take effect
//	LookAheadInitMarginReq,
//	LookAheadMaintMarginReq,
//	LookAheadAvailableFunds,
//	LookAheadExcessLiquidity,
//	HighestSeverity - A measure of how close the account is to liquidation.
//	DayTradesRemaining - The Number of Open/Close trades a user could put on before Pattern Day Trading is detected.
//		A value of "-1"	means that the user can put on unlimited day trades.
//	Leverage - GrossPositionValue / NetLiquidation
//	$LEDGER - Single flag to relay all cash balance tags*, only in base	currency.
//	$LEDGER:CURRENCY - Single flag to relay all cash balance tags*, only in	the specified currency.
//	$LEDGER:ALL - Single flag to relay all cash balance tags* in all currencies.
func (client *EClient) ReqAccountSummary(reqID int64, groupName string, tags string) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_ACCOUNT_SUMMARY) {
		c.reqAccountSummaryProtoBuf(createAccountSummaryRequestProto(reqID, groupName, tags))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REQ_ACCOUNT_SUMMARY)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)
	me.encodeString(groupName)
	me.encodeString(tags)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqAccountSummaryProtoBuf(accountSummaryRequestProto *protobuf.AccountSummaryRequest) {

	reqID := NO_VALID_ID
	if accountSummaryRequestProto.ReqId != nil {
		reqID = int64(*accountSummaryRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REQ_ACCOUNT_SUMMARY + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(accountSummaryRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelAccountSummary cancels the request for Account Window Summary tab data.
// reqId is the ID of the data request being canceled.
func (client *EClient) CancelAccountSummary(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_ACCOUNT_SUMMARY) {
		c.cancelAccountSummaryProtoBuf(createCancelAccountSummaryRequestProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_ACCOUNT_SUMMARY)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelAccountSummaryProtoBuf(cancelAccountSummaryRequestProto *protobuf.CancelAccountSummary) {

	reqID := NO_VALID_ID
	if cancelAccountSummaryRequestProto.ReqId != nil {
		reqID = int64(*cancelAccountSummaryRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_ACCOUNT_SUMMARY + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelAccountSummaryRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqPositions requests real-time position data for all accounts.
func (client *EClient) ReqPositions() {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_POSITIONS) {
		c.reqPositionsProtoBuf(createPositionsRequestProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_POSITIONS {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support positions request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_POSITIONS)
	me.encodeInt(VERSION)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqPositionsProtoBuf(positionsRequestProto *protobuf.PositionsRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_POSITIONS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(positionsRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())

}

// CancelPositions cancels real-time position updates.
func (client *EClient) CancelPositions() {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_POSITIONS) {
		c.cancelPositionsProtoBuf(createCancelPositionsRequestProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_POSITIONS {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support positions request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_POSITIONS)
	me.encodeInt(VERSION)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelPositionsProtoBuf(cancelPositionsRequestProto *protobuf.CancelPositions) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}
	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_POSITIONS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelPositionsRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqPositionsMulti requests the positions for account and/or model.
// Results are delivered via EWrapper.positionMulti() and EWrapper.positionMultiEnd().
func (client *EClient) ReqPositionsMulti(reqID int64, account string, modelCode string) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_POSITIONS_MULTI) {
		c.reqPositionsMultiProtoBuf(createPositionsMultiRequestProto(reqID, account, modelCode))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_MODELS_SUPPORT {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support positions multi request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REQ_POSITIONS_MULTI)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)
	me.encodeString(account)
	me.encodeString(modelCode)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqPositionsMultiProtoBuf(positionsMultiRequestProto *protobuf.PositionsMultiRequest) {

	reqID := NO_VALID_ID
	if positionsMultiRequestProto.ReqId != nil {
		reqID = int64(*positionsMultiRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REQ_POSITIONS_MULTI + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(positionsMultiRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelPositionsMulti cancels the positions update of assigned account.
func (client *EClient) CancelPositionsMulti(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_POSITIONS_MULTI) {
		c.cancelPositionsMultiProtoBuf(createCancelPositionsMultiRequestProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_MODELS_SUPPORT {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support cancel positions multi request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_POSITIONS_MULTI)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelPositionsMultiProtoBuf(cancelPositionsMultiRequestProto *protobuf.CancelPositionsMulti) {

	reqID := NO_VALID_ID
	if cancelPositionsMultiRequestProto.ReqId != nil {
		reqID = int64(*cancelPositionsMultiRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_POSITIONS_MULTI + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelPositionsMultiRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqAccountUpdatesMulti requests account updates for account and/or model.
func (client *EClient) ReqAccountUpdatesMulti(reqID int64, account string, modelCode string, ledgerAndNLV bool) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_ACCOUNT_UPDATES_MULTI) {
		c.reqAccountUpdatesMultiProtoBuf(createAccountUpdatesMultiRequestProto(reqID, account, modelCode, ledgerAndNLV))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_MODELS_SUPPORT {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support account updates multi request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(6)

	me.encodeMsgID(REQ_ACCOUNT_UPDATES_MULTI)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)
	me.encodeString(account)
	me.encodeString(modelCode)
	me.encodeBool(ledgerAndNLV)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqAccountUpdatesMultiProtoBuf(accountUpdatesMultiRequestProto *protobuf.AccountUpdatesMultiRequest) {

	reqID := NO_VALID_ID
	if accountUpdatesMultiRequestProto.ReqId != nil {
		reqID = int64(*accountUpdatesMultiRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(6)

	me.encodeMsgID(REQ_ACCOUNT_UPDATES_MULTI + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(accountUpdatesMultiRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelAccountUpdatesMulti cancels account update for reqID.
func (client *EClient) CancelAccountUpdatesMulti(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_ACCOUNT_UPDATES_MULTI) {
		c.cancelAccountUpdatesMultiProtoBuf(createCancelAccountUpdatesMultiRequestProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_MODELS_SUPPORT {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support cancel account updates multi request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_ACCOUNT_UPDATES_MULTI)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelAccountUpdatesMultiProtoBuf(cancelAccountUpdatesMultiRequestProto *protobuf.CancelAccountUpdatesMulti) {

	reqID := NO_VALID_ID
	if cancelAccountUpdatesMultiRequestProto.ReqId != nil {
		reqID = int64(*cancelAccountUpdatesMultiRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_ACCOUNT_UPDATES_MULTI + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelAccountUpdatesMultiRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Daily PnL
// 	##########################################################################

// ReqPnL requests and subscribe the PnL of assigned account.
func (client *EClient) ReqPnL(reqID int64, account string, modelCode string) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_PNL) {
		c.reqPnLProtoBuf(createPnLRequestProto(reqID, account, modelCode))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_PNL {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support PnL request.", "")
		return
	}

	me := c.newMsgEncoder(4)

	me.encodeMsgID(REQ_PNL)
	me.encodeInt64(reqID)
	me.encodeString(account)
	me.encodeString(modelCode)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqPnLProtoBuf(pnlRequestProto *protobuf.PnLRequest) {

	reqID := NO_VALID_ID
	if pnlRequestProto.ReqId != nil {
		reqID = int64(*pnlRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(4)

	me.encodeMsgID(REQ_PNL + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(pnlRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelPnL cancels the PnL update of assigned account.
func (client *EClient) CancelPnL(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_PNL) {
		c.cancelPnLProtoBuf(createCancelPnLProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_PNL {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support PnL request.", "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_PNL)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelPnLProtoBuf(cancelPnLProto *protobuf.CancelPnL) {

	reqID := NO_VALID_ID
	if cancelPnLProto.ReqId != nil {
		reqID = int64(*cancelPnLProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_PNL + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelPnLProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqPnLSingle request and subscribe the single contract PnL of assigned account.
func (client *EClient) ReqPnLSingle(reqID int64, account string, modelCode string, contractID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_PNL_SINGLE) {
		c.reqPnLSingleProtoBuf(createPnLSingleRequestProto(reqID, account, modelCode, contractID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_PNL {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support PnL request.", "")
		return
	}

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REQ_PNL_SINGLE)
	me.encodeInt64(reqID)
	me.encodeString(account)
	me.encodeString(modelCode)
	me.encodeInt64(contractID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqPnLSingleProtoBuf(pnlSingleRequestProto *protobuf.PnLSingleRequest) {

	reqID := NO_VALID_ID
	if pnlSingleRequestProto.ReqId != nil {
		reqID = int64(*pnlSingleRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REQ_PNL_SINGLE + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(pnlSingleRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelPnLSingle cancel the single contract PnL update of assigned account.
func (client *EClient) CancelPnLSingle(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_PNL_SINGLE) {
		c.cancelPnLSingleProtoBuf(createCancelPnLSingleProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_PNL {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support PnL request.", "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_PNL_SINGLE)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelPnLSingleProtoBuf(cancelPnLSingleProto *protobuf.CancelPnLSingle) {

	reqID := NO_VALID_ID
	if cancelPnLSingleProto.ReqId != nil {
		reqID = int64(*cancelPnLSingleProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_PNL_SINGLE + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelPnLSingleProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Executions
// 	##########################################################################

// ReqExecutions downloads the execution reports that meet the filter criteria to the client via the execDetails() function.
// To view executions beyond the past 24 hours, open the Trade Log in TWS and, while the Trade Log is displayed, request the executions again from the API.
// reqId is the ID of the data request. Ensures that responses are matched to requests if several requests are in process.
// execFilter contains attributes that describe the filter criteria used to determine which execution reports are returned.
// NOTE: Time format must be 'yyyymmdd-hh:mm:ss' Eg: '20030702-14:55'
func (client *EClient) ReqExecutions(reqID int64, execFilter *ExecutionFilter) {
	c := client.ready.Load()
	if execFilter == nil {
		execFilter = NewExecutionFilter()
	}

	if c.useProtoBuf(REQ_EXECUTIONS) {
		c.reqExecutionProtobuf(createExecutionRequestProto(reqID, execFilter))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_PARAMETRIZED_DAYS_OF_EXECUTIONS && (execFilter.LastNDays != UNSET_INT || execFilter.SpecificDates != nil) {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support last N days and specific dates parameters.", "")
		return
	}

	const VERSION = 3

	me := c.newMsgEncoder(14)

	me.encodeMsgID(REQ_EXECUTIONS)
	me.encodeInt(VERSION)

	if c.serverVersion >= MIN_SERVER_VER_EXECUTION_DATA_CHAIN {
		me.encodeInt64(reqID)
	}

	me.encodeInt64(execFilter.ClientID)
	me.encodeString(execFilter.AcctCode)
	me.encodeString(execFilter.Time)
	me.encodeString(execFilter.Symbol)
	me.encodeString(execFilter.SecType)
	me.encodeString(execFilter.Exchange)
	me.encodeString(execFilter.Side)

	if c.serverVersion >= MIN_SERVER_VER_PARAMETRIZED_DAYS_OF_EXECUTIONS {
		me.encodeInt64(execFilter.LastNDays)
		specificDatesCount := len(execFilter.SpecificDates)
		me.encodeInt(specificDatesCount)
		for _, date := range execFilter.SpecificDates {
			me.encodeInt64(date)
		}
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqExecutionProtobuf(executionRequestProto *protobuf.ExecutionRequest) {

	reqID := NO_VALID_ID
	if executionRequestProto.ReqId != nil {
		reqID = int64(*executionRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(14)

	me.encodeMsgID(REQ_EXECUTIONS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(executionRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Contract Details
// 	##########################################################################

// ReqContractDetails downloads all details for a particular underlying.
// The contract details will be received via the contractDetails() function on the EWrapper.
func (client *EClient) ReqContractDetails(reqID int64, contract *Contract) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_CONTRACT_DATA) {
		c.reqContractDataProtoBuf(createContractDataRequestProto(reqID, contract))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_SEC_ID_TYPE && (contract.SecIDType != "" || contract.SecID != "") {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support secIdType and secId parameters.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_TRADING_CLASS && contract.TradingClass != "" {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support tradingClass parameter in reqContractDetails.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_LINKING && contract.PrimaryExchange != "" {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support primaryExchange parameter in reqContractDetails.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_BOND_ISSUERID && contract.IssuerID != "" {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support issuerId parameter in reqContractDetails.", "")
		return
	}

	const VERSION = 8

	me := c.newMsgEncoder(21)

	me.encodeMsgID(REQ_CONTRACT_DATA)
	me.encodeInt(VERSION)

	if c.serverVersion >= MIN_SERVER_VER_CONTRACT_DATA_CHAIN {
		me.encodeInt64(reqID)
	}

	me.encodeInt64(contract.ConID) // srv v37 and above
	me.encodeString(contract.Symbol)
	me.encodeString(contract.SecType)
	me.encodeString(contract.LastTradeDateOrContractMonth)
	me.encodeFloatMax(contract.Strike)
	me.encodeString(contract.Right)
	me.encodeString(contract.Multiplier) // srv v15 and above

	if c.serverVersion >= MIN_SERVER_VER_PRIMARYEXCH {
		me.encodeString(contract.Exchange)
		me.encodeString(contract.PrimaryExchange)
	} else if c.serverVersion >= MIN_SERVER_VER_LINKING {
		if contract.PrimaryExchange != "" && (contract.Exchange == "BEST" || contract.Exchange == "SMART") {
			me.encodeString(contract.Exchange + ":" + contract.PrimaryExchange)
		} else {
			me.encodeString(contract.Exchange)
		}
	}

	me.encodeString(contract.Currency)
	me.encodeString(contract.LocalSymbol)

	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeString(contract.TradingClass)

	}
	me.encodeBool(contract.IncludeExpired) //  srv v31 and above

	if c.serverVersion >= MIN_SERVER_VER_SEC_ID_TYPE {
		me.encodeString(contract.SecIDType)
		me.encodeString(contract.SecID)
	}

	if c.serverVersion >= MIN_SERVER_VER_BOND_ISSUERID {
		me.encodeString(contract.IssuerID)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqContractDataProtoBuf(contractDataRequestProto *protobuf.ContractDataRequest) {

	reqID := NO_VALID_ID
	if contractDataRequestProto.ReqId != nil {
		reqID = int64(*contractDataRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(21)

	me.encodeMsgID(REQ_CONTRACT_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(contractDataRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Market Depth
// 	##########################################################################

// ReqMktDepthExchanges requests market depth exchanges.
func (client *EClient) ReqMktDepthExchanges() {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_MKT_DEPTH_EXCHANGES) {
		c.reqMarketDepthExchangesProtoBuf(createMarketDepthExchangesRequestProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_MKT_DEPTH_EXCHANGES {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support market depth exchanges request.", "")
		return
	}

	me := c.newMsgEncoder(1)

	me.encodeMsgID(REQ_MKT_DEPTH_EXCHANGES)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqMarketDepthExchangesProtoBuf(marketDepthExchangesRequestProto *protobuf.MarketDepthExchangesRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(1)

	me.encodeMsgID(REQ_MKT_DEPTH_EXCHANGES + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(marketDepthExchangesRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqMktDepth requests the market depth for a specific contract.
// The market depth will be returned by the updateMktDepth() and updateMktDepthL2() events.
// Requests the contract's market depth (order book). Note this request must be direct-routed to an exchange and not smart-routed.
// The number of simultaneous market depth requests allowed in an account is calculated based on a formula
// that looks at an accounts equity, commissions and fees, and quote booster packs.
// reqId is the ticker id. It must be a unique value. When the market depth data returns, it will be identified by this tag.
// This is also used when canceling the market depth
// contract contains a description of the contract for which market depth data is being requested.
// numRows specifies the numRowsumber of market depth rows to display.
// isSmartDepth	specifies SMART depth request.
// mktDepthOptions is for internal use only. Use default value XYZ.
func (client *EClient) ReqMktDepth(reqID int64, contract *Contract, numRows int, isSmartDepth bool, mktDepthOptions []TagValue) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_MKT_DEPTH) {
		c.reqMarketDepthProtoBuf(createMarketDepthRequestProto(reqID, contract, int64(numRows), isSmartDepth, mktDepthOptions))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_TRADING_CLASS {
		if contract.TradingClass != "" || contract.ConID > 0 {
			c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support conId and tradingClass parameters in reqMktDepth.", "")
			return
		}
	}

	if c.serverVersion < MIN_SERVER_VER_SMART_DEPTH && isSmartDepth {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support SMART depth request.", "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_MKT_DEPTH_PRIM_EXCHANGE && contract.PrimaryExchange != "" {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support primaryExchange parameter in reqMktDepth.", "")
		return
	}

	const VERSION = 5

	me := c.newMsgEncoder(17)

	// send req mkt data msg
	me.encodeMsgID(REQ_MKT_DEPTH)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	// send contract fields
	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeInt64(contract.ConID)
	}

	me.encodeString(contract.Symbol)
	me.encodeString(contract.SecType)
	me.encodeString(contract.LastTradeDateOrContractMonth)
	me.encodeFloatMax(contract.Strike)
	me.encodeString(contract.Right)
	me.encodeString(contract.Multiplier) // srv v15 and above
	me.encodeString(contract.Exchange)

	if c.serverVersion >= MIN_SERVER_VER_MKT_DEPTH_PRIM_EXCHANGE {
		me.encodeString(contract.PrimaryExchange)
	}

	me.encodeString(contract.Currency)
	me.encodeString(contract.LocalSymbol)

	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeString(contract.TradingClass)
	}

	me.encodeInt(numRows) // srv v19 and above

	if c.serverVersion >= MIN_SERVER_VER_SMART_DEPTH {
		me.encodeBool(isSmartDepth)
	}

	// send mktDepthOptions parameter
	if c.serverVersion >= MIN_SERVER_VER_LINKING {
		me.encodeTagValues(mktDepthOptions)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqMarketDepthProtoBuf(marketDepthRequestProto *protobuf.MarketDepthRequest) {

	reqID := NO_VALID_ID
	if marketDepthRequestProto.ReqId != nil {
		reqID = int64(*marketDepthRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(17)

	me.encodeMsgID(REQ_MKT_DEPTH + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(marketDepthRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelMktDepth cancels market depth updates.
func (client *EClient) CancelMktDepth(reqID int64, isSmartDepth bool) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_MKT_DEPTH) {
		c.cancelMarketDepthProtoBuf(createCancelMarketDepthProto(reqID, isSmartDepth))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_SMART_DEPTH && isSmartDepth {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support SMART depth cancel.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(4)

	me.encodeMsgID(CANCEL_MKT_DEPTH)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	if c.serverVersion >= MIN_SERVER_VER_SMART_DEPTH {
		me.encodeBool(isSmartDepth)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelMarketDepthProtoBuf(cancelMarketDepthProto *protobuf.CancelMarketDepth) {

	reqID := NO_VALID_ID
	if cancelMarketDepthProto.ReqId != nil {
		reqID = int64(*cancelMarketDepthProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(4)

	me.encodeMsgID(CANCEL_MKT_DEPTH + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelMarketDepthProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		News Bulletins
// 	##########################################################################

// ReqNewsBulletins requests and subcribe the news bulletins.
// Each bulletin will be returned by the updateNewsBulletin() event.
//
// If allMsgs sets to TRUE, returns all the existing bulletins for the currencyent day and any new ones.
// If allMsgs sets to FALSE, will only return new bulletins.
func (client *EClient) ReqNewsBulletins(allMsgs bool) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_NEWS_BULLETINS) {
		c.reqNewsBulletinsProtoBuf(createNewsBulletinsRequestProto(allMsgs))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_NEWS_BULLETINS)
	me.encodeInt(VERSION)
	me.encodeBool(allMsgs)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqNewsBulletinsProtoBuf(newsBulletinsRequestProto *protobuf.NewsBulletinsRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_NEWS_BULLETINS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(newsBulletinsRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelNewsBulletins cancels the news bulletins updates
func (client *EClient) CancelNewsBulletins() {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_NEWS_BULLETINS) {
		c.cancelNewsBulletinsProtoBuf(createCancelNewsBulletinsProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_NEWS_BULLETINS)
	me.encodeInt(VERSION)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelNewsBulletinsProtoBuf(cancelNewsBulletinsProto *protobuf.CancelNewsBulletins) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_NEWS_BULLETINS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelNewsBulletinsProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Financials Advisor
// 	##########################################################################

// ReqManagedAccts requests the list of managed accounts.
// The result will be delivered via wrapper.ManagedAccounts().
// This request can only be made when connected to a FA managed account.
func (client *EClient) ReqManagedAccts() {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_MANAGED_ACCTS) {
		c.reqManagedAcctsProtoBuf(createManagedAccountsRequestProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_MANAGED_ACCTS)
	me.encodeInt(VERSION)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqManagedAcctsProtoBuf(managedAccountsRequestProto *protobuf.ManagedAccountsRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_MANAGED_ACCTS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(managedAccountsRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())

}

// RequestFA requests fa.
// The data returns in an XML string via wrapper.ReceiveFA().
// faData is 1->"GROUPS", 3->"ALIASES".
func (client *EClient) RequestFA(faDataType FaDataType) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_FA) {
		c.reqFAProtoBuf(createFARequestProto(int64(faDataType)))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_FA_PROFILE_DESUPPORT && faDataType == 2 {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), FA_PROFILE_NOT_SUPPORTED.Code, FA_PROFILE_NOT_SUPPORTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_FA)
	me.encodeInt(VERSION)
	me.encodeInt(int(faDataType))

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqFAProtoBuf(faRequestProto *protobuf.FARequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_FA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(faRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())

}

// ReplaceFA replaces the FA configuration information from the API.
// Note that this can also be done manually in TWS itself.
// faData specifies the type of Financial Advisor configuration data being requested.
// 1 = GROUPS
// 3 = ACCOUNT ALIASES
// cxml is the XML string containing the new FA configuration information.
func (client *EClient) ReplaceFA(reqID int64, faDataType FaDataType, cxml string) {
	c := client.ready.Load()
	if c.useProtoBuf(REPLACE_FA) {
		c.replaceFAProtoBuf(createFAReplaceProto(reqID, int64(faDataType), cxml))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion >= MIN_SERVER_VER_REPLACE_FA_END && faDataType == 2 {
		c.wrapper.Error(reqID, currentTimeMillis(), FA_PROFILE_NOT_SUPPORTED.Code, FA_PROFILE_NOT_SUPPORTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REPLACE_FA)
	me.encodeInt(VERSION)
	me.encodeInt(int(faDataType))
	me.encodeString(cxml)

	if c.serverVersion >= MIN_SERVER_VER_REPLACE_FA_END {
		me.encodeInt64(reqID)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) replaceFAProtoBuf(faReplaceProto *protobuf.FAReplace) {

	reqID := NO_VALID_ID
	if faReplaceProto.ReqId != nil {
		reqID = int64(*faReplaceProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REPLACE_FA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(faReplaceProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Historical Data
// 	##########################################################################

// ReqHistoricalData requests historical data and subcribe the new data if keepUpToDate is assigned.
// Requests contracts' historical data. When requesting historical data, a finishing time and date is required along with a duration string.
// Result will be delivered via wrapper.HistoricalData()
// reqId the id of the request. Must be a unique value. When the market data returns, it whatToShowill be identified by this tag.
// This is also used when canceling the market data.
// contract contains a description of the contract for which market data is being requested.
// endDateTime defines a query end date and time at any point during the past six months in the format:
// yyyymmdd HH:mm:ss ttt where "ttt" is the optional time zone.
// durationStr set the query duration up to one week, using a time unit of seconds, days or weeks.
// Valid values include any integer followed by a space and then S (seconds), D (days) or W (week).
// If no unit is specified, seconds is used.
// barSizeSetting specifies the size of the bars that will be returned (within IB/TWS listimits).
// Valid values include:
// 	1 sec
// 	5 secs
// 	15 secs
// 	30 secs
// 	1 min
// 	2 mins
// 	3 mins
// 	5 mins
// 	15 mins
// 	30 mins
// 	1 hour
// 	1 day
// whatToShow determines the nature of data beinging extracted.
// Valid values include:
// 	TRADES
// 	MIDPOINT
// 	BID
// 	ASK
// 	BID_ASK
// 	HISTORICAL_VOLATILITY
// 	OPTION_IMPLIED_VOLATILITY
// useRTH determines whether to return all data available during the requested time span,
// or only data that falls within regular trading hours.
// Valid values include:
// 	0 - all data is returned even where the market in question was outside of its
// 	regular trading hours.
// 	1 - only data within the regular trading hours is returned, even if the
// 	requested time span falls partially or completely outside of the RTH.
// formatDate determines the date format applied to returned bars.
// Valid values include:
// 	1 - dates applying to bars returned in the format: yyyymmdd{space}{space}hh:mm:dd
// 	2 - dates are returned as a long integer specifying the number of seconds since
// 		1/1/1970 GMT.
// chartOptions is for internal use only. Use default value XYZ.

func (client *EClient) ReqHistoricalData(reqID int64, contract *Contract, endDateTime string, duration string, barSize string, whatToShow string, useRTH bool, formatDate int, keepUpToDate bool, chartOptions []TagValue) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_HISTORICAL_DATA) {
		c.reqHistoricalDataProtoBuf(createHistoricalDataRequestProto(reqID, contract, endDateTime, duration, barSize, whatToShow, useRTH, formatDate, keepUpToDate, chartOptions))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_TRADING_CLASS {
		if contract.TradingClass != "" || contract.ConID > 0 {
			c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg, "")
		}
	}

	const VERSION = 6

	me := c.newMsgEncoder(20)

	me.encodeMsgID(REQ_HISTORICAL_DATA)

	if c.serverVersion <= MIN_SERVER_VER_SYNT_REALTIME_BARS {
		me.encodeInt(VERSION)
	}

	me.encodeInt64(reqID)

	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeInt64(contract.ConID)
	}

	me.encodeString(contract.Symbol)
	me.encodeString(contract.SecType)
	me.encodeString(contract.LastTradeDateOrContractMonth)
	me.encodeFloatMax(contract.Strike)
	me.encodeString(contract.Right)
	me.encodeString(contract.Multiplier)
	me.encodeString(contract.Exchange)
	me.encodeString(contract.PrimaryExchange)
	me.encodeString(contract.Currency)
	me.encodeString(contract.LocalSymbol)

	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeString(contract.TradingClass)
	}

	me.encodeBool(contract.IncludeExpired)
	me.encodeString(endDateTime)
	me.encodeString(barSize)
	me.encodeString(duration)
	me.encodeBool(useRTH)
	me.encodeString(whatToShow)
	me.encodeInt(formatDate)

	if contract.SecType == "BAG" {
		me.encodeInt(len(contract.ComboLegs))
		for _, comboLeg := range contract.ComboLegs {
			me.encodeInt64(comboLeg.ConID)
			me.encodeInt64(comboLeg.Ratio)
			me.encodeString(comboLeg.Action)
			me.encodeString(comboLeg.Exchange)
		}
	}

	if c.serverVersion >= MIN_SERVER_VER_SYNT_REALTIME_BARS {
		me.encodeBool(keepUpToDate)
	}

	if c.serverVersion >= MIN_SERVER_VER_LINKING {
		me.encodeTagValues(chartOptions)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqHistoricalDataProtoBuf(historicalDataRequestProto *protobuf.HistoricalDataRequest) {

	reqID := NO_VALID_ID
	if historicalDataRequestProto.ReqId != nil {
		reqID = int64(*historicalDataRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(20)

	me.encodeMsgID(REQ_HISTORICAL_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(historicalDataRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelHistoricalData cancels the update of historical data.
// Used if an internet disconnect has occurred or the results of a query are otherwise delayed and the application is no longer interested in receiving the data.
// reqId, the ticker ID, must be a unique value.
func (client *EClient) CancelHistoricalData(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_HISTORICAL_DATA) {
		c.cancelHistoricalDataProtoBuf(createCancelHistoricalDataProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_HISTORICAL_DATA)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelHistoricalDataProtoBuf(cancelHistoricalDataProto *protobuf.CancelHistoricalData) {

	reqID := NO_VALID_ID
	if cancelHistoricalDataProto.ReqId != nil {
		reqID = int64(*cancelHistoricalDataProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_HISTORICAL_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelHistoricalDataProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqHeadTimeStamp request the head timestamp of assigned contract.
// call this func to get the headmost data you can get
func (client *EClient) ReqHeadTimeStamp(reqID int64, contract *Contract, whatToShow string, useRTH bool, formatDate int) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_HEAD_TIMESTAMP) {
		c.reqHeadTimestampProtoBuf(createHeadTimestampRequestProto(reqID, contract, whatToShow, useRTH, formatDate))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_HEAD_TIMESTAMP {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support head time stamp requests.", "")
		return
	}

	me := c.newMsgEncoder(19)

	me.encodeMsgID(REQ_HEAD_TIMESTAMP)
	me.encodeInt64(reqID)
	me.encodeContract(contract)
	me.encodeBool(useRTH)
	me.encodeString(whatToShow)
	me.encodeInt(formatDate)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqHeadTimestampProtoBuf(headTimestampRequestProto *protobuf.HeadTimestampRequest) {

	reqID := NO_VALID_ID
	if headTimestampRequestProto.ReqId != nil {
		reqID = int64(*headTimestampRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(19)

	me.encodeMsgID(REQ_HEAD_TIMESTAMP + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(headTimestampRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelHeadTimeStamp cancels the head timestamp data.
func (client *EClient) CancelHeadTimeStamp(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_HEAD_TIMESTAMP) {
		c.cancelHeadTimestampProtoBuf(createCancelHeadTimestampProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_CANCEL_HEADTIMESTAMP {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support head time stamp requests.", "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_HEAD_TIMESTAMP)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelHeadTimestampProtoBuf(cancelHeadTimestampProto *protobuf.CancelHeadTimestamp) {

	reqID := NO_VALID_ID
	if cancelHeadTimestampProto.ReqId != nil {
		reqID = int64(*cancelHeadTimestampProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_HEAD_TIMESTAMP + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelHeadTimestampProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqHistogramData requests histogram data.
func (client *EClient) ReqHistogramData(reqID int64, contract *Contract, useRTH bool, timePeriod string) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_HISTOGRAM_DATA) {
		c.reqHistogramDataProtoBuf(createHistogramDataRequestProto(reqID, contract, useRTH, timePeriod))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_HISTOGRAM {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support histogram requests..", "")
		return
	}

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REQ_HISTOGRAM_DATA)
	me.encodeInt64(reqID)
	me.encodeContract(contract)
	me.encodeBool(useRTH)
	me.encodeString(timePeriod)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqHistogramDataProtoBuf(histogramDataRequestProto *protobuf.HistogramDataRequest) {

	reqID := NO_VALID_ID
	if histogramDataRequestProto.ReqId != nil {
		reqID = int64(*histogramDataRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REQ_HISTOGRAM_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(histogramDataRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelHistogramData cancels histogram data.
func (client *EClient) CancelHistogramData(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_HISTOGRAM_DATA) {
		c.cancelHistogramDataProtoBuf(createCancelHistogramDataProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_HISTOGRAM {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support histogram requests..", "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_HISTOGRAM_DATA)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelHistogramDataProtoBuf(cancelHistogramDataProto *protobuf.CancelHistogramData) {

	reqID := NO_VALID_ID
	if cancelHistogramDataProto.ReqId != nil {
		reqID = int64(*cancelHistogramDataProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_HISTOGRAM_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelHistogramDataProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqHistoricalTicks requests historical ticks.
func (client *EClient) ReqHistoricalTicks(reqID int64, contract *Contract, startDateTime string, endDateTime string, numberOfTicks int, whatToShow string, useRTH bool, ignoreSize bool, miscOptions []TagValue) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_HISTORICAL_TICKS) {
		c.reqHistoricalTicksProtoBuf(createHistoricalTicksRequestProto(reqID, contract, startDateTime, endDateTime, numberOfTicks, whatToShow, useRTH, ignoreSize, miscOptions))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_HISTORICAL_TICKS {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support historical ticks requests..", "")
		return
	}

	me := c.newMsgEncoder(22)

	me.encodeMsgID(REQ_HISTORICAL_TICKS)
	me.encodeInt64(reqID)
	me.encodeContract(contract)
	me.encodeString(startDateTime)
	me.encodeString(endDateTime)
	me.encodeInt(numberOfTicks)
	me.encodeString(whatToShow)
	me.encodeBool(useRTH)
	me.encodeBool(ignoreSize)
	me.encodeTagValues(miscOptions)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqHistoricalTicksProtoBuf(historicalTicksRequestProto *protobuf.HistoricalTicksRequest) {

	reqID := NO_VALID_ID
	if historicalTicksRequestProto.ReqId != nil {
		reqID = int64(*historicalTicksRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(22)

	me.encodeMsgID(REQ_HISTORICAL_TICKS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(historicalTicksRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Market Scanners
// 	##########################################################################

// ReqScannerParameters requests an XML string that describes all possible scanner queries.
func (client *EClient) ReqScannerParameters() {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_SCANNER_PARAMETERS) {
		c.reqScannerParametersProtoBuf(createScannerParametersRequestProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_SCANNER_PARAMETERS)
	me.encodeInt(VERSION)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqScannerParametersProtoBuf(scannerParametersRequestProto *protobuf.ScannerParametersRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_SCANNER_PARAMETERS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(scannerParametersRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqScannerSubscription subcribes a scanner that matched the subcription.
// reqId, the ticker ID, must be a unique value.
// scannerSubscription contains possible parameters used to filter results.
// scannerSubscriptionOptions is for internal use only.Use default value XYZ.
func (client *EClient) ReqScannerSubscription(reqID int64, subscription *ScannerSubscription, scannerSubscriptionOptions []TagValue, scannerSubscriptionFilterOptions []TagValue) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_SCANNER_SUBSCRIPTION) {
		c.reqScannerSubscriptionProtoBuf(createScannerSubscriptionRequestProto(reqID, subscription, scannerSubscriptionOptions, scannerSubscriptionFilterOptions))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_SCANNER_GENERIC_OPTS && len(scannerSubscriptionFilterOptions) > 0 {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support API scanner subscription generic filter options", "")
		return
	}

	const VERSION = 4

	me := c.newMsgEncoder(25)

	me.encodeMsgID(REQ_SCANNER_SUBSCRIPTION)

	if c.serverVersion < MIN_SERVER_VER_SCANNER_GENERIC_OPTS {
		me.encodeInt(VERSION)
	}

	me.encodeInt64(reqID)
	me.encodeIntMax(subscription.NumberOfRows)
	me.encodeString(subscription.Instrument)
	me.encodeString(subscription.LocationCode)
	me.encodeString(subscription.ScanCode)
	me.encodeFloatMax(subscription.AbovePrice)
	me.encodeFloatMax(subscription.BelowPrice)
	me.encodeIntMax(subscription.AboveVolume)
	me.encodeFloatMax(subscription.MarketCapAbove)
	me.encodeFloatMax(subscription.MarketCapBelow)
	me.encodeString(subscription.MoodyRatingAbove)
	me.encodeString(subscription.MoodyRatingBelow)
	me.encodeString(subscription.SpRatingAbove)
	me.encodeString(subscription.SpRatingBelow)
	me.encodeString(subscription.MaturityDateAbove)
	me.encodeString(subscription.MaturityDateBelow)
	me.encodeFloatMax(subscription.CouponRateAbove)
	me.encodeFloatMax(subscription.CouponRateBelow)
	me.encodeBool(subscription.ExcludeConvertible)
	me.encodeIntMax(subscription.AverageOptionVolumeAbove)
	me.encodeString(subscription.ScannerSettingPairs)
	me.encodeString(subscription.StockTypeFilter)

	if c.serverVersion >= MIN_SERVER_VER_SCANNER_GENERIC_OPTS {
		me.encodeTagValues(scannerSubscriptionFilterOptions)
	}

	if c.serverVersion >= MIN_SERVER_VER_LINKING {
		me.encodeTagValues(scannerSubscriptionOptions)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqScannerSubscriptionProtoBuf(scannerSubscriptionRequestProto *protobuf.ScannerSubscriptionRequest) {

	reqID := NO_VALID_ID
	if scannerSubscriptionRequestProto.ReqId != nil {
		reqID = int64(*scannerSubscriptionRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(25)

	me.encodeMsgID(REQ_SCANNER_SUBSCRIPTION + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(scannerSubscriptionRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelScannerSubscription cancel scanner.
// reqId is the unique ticker ID used for subscription.
func (client *EClient) CancelScannerSubscription(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_SCANNER_SUBSCRIPTION) {
		c.cancelScannerSubscriptionProtoBuf(createCancelScannerSubscriptionProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_SCANNER_SUBSCRIPTION)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelScannerSubscriptionProtoBuf(cancelScannerSubscriptionProto *protobuf.CancelScannerSubscription) {

	reqID := NO_VALID_ID
	if cancelScannerSubscriptionProto.ReqId != nil {
		reqID = int64(*cancelScannerSubscriptionProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_SCANNER_SUBSCRIPTION + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelScannerSubscriptionProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Real Time Bars
// 	##########################################################################

// ReqRealTimeBars requests realtime bars.
// Result will be delivered via wrapper.RealtimeBar().
// reqId, the ticker ID, must be a unique value. When the data is received, it will be identified by this Id.
// This is also used when canceling the request.
// contract contains a description of the contract for which real time bars are being requested.
// barSize, Currently only supports 5 second bars, if any other	value is used, an exception will be thrown.
// whatToShow determines the nature of the data extracted.
// Valid includes:
//
//	TRADES
//	BID
//	ASK
//	MIDPOINT
//
// useRTH sets regular Trading Hours only.
// Valid values include:
//
//	0 = all data available during the time span requested is returned,
//		including time intervals when the market in question was
//		outside of regular trading hours.
//	1 = only data within the regular trading hours for the product
//		requested is returned, even if the time time span falls
//		partially or completely outside.
//
// realTimeBarOptions is for internal use only. Use default value XYZ.
func (client *EClient) ReqRealTimeBars(reqID int64, contract *Contract, barSize int, whatToShow string, useRTH bool, realTimeBarsOptions []TagValue) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_REAL_TIME_BARS) {
		c.reqRealTimeBarsProtoBuf(createRealTimeBarsRequestProto(reqID, contract, barSize, whatToShow, useRTH, realTimeBarsOptions))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_TRADING_CLASS && contract.TradingClass != "" {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support conId and tradingClass parameter in reqRealTimeBars.", "")
		return
	}

	const VERSION = 3

	me := c.newMsgEncoder(19)

	me.encodeMsgID(REQ_REAL_TIME_BARS)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeInt64(contract.ConID)
	}

	me.encodeString(contract.Symbol)
	me.encodeString(contract.SecType)
	me.encodeString(contract.LastTradeDateOrContractMonth)
	me.encodeFloatMax(contract.Strike)
	me.encodeString(contract.Right)
	me.encodeString(contract.Multiplier)
	me.encodeString(contract.Exchange)
	me.encodeString(contract.PrimaryExchange)
	me.encodeString(contract.Currency)
	me.encodeString(contract.LocalSymbol)

	if c.serverVersion >= MIN_SERVER_VER_TRADING_CLASS {
		me.encodeString(contract.TradingClass)
	}

	me.encodeInt(barSize)
	me.encodeString(whatToShow)
	me.encodeBool(useRTH)

	if c.serverVersion >= MIN_SERVER_VER_LINKING {
		me.encodeTagValues(realTimeBarsOptions)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqRealTimeBarsProtoBuf(realTimeBarsRequestProto *protobuf.RealTimeBarsRequest) {

	reqID := NO_VALID_ID
	if realTimeBarsRequestProto.ReqId != nil {
		reqID = int64(*realTimeBarsRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(19)

	me.encodeMsgID(REQ_REAL_TIME_BARS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(realTimeBarsRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelRealTimeBars cancels realtime bars.
func (client *EClient) CancelRealTimeBars(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_REAL_TIME_BARS) {
		c.cancelRealTimeBarsProtoBuf(createCancelRealTimeBarsProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_REAL_TIME_BARS)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelRealTimeBarsProtoBuf(cancelRealTimeBarsProto *protobuf.CancelRealTimeBars) {

	reqID := NO_VALID_ID
	if cancelRealTimeBarsProto.ReqId != nil {
		reqID = int64(*cancelRealTimeBarsProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(CANCEL_REAL_TIME_BARS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelRealTimeBarsProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		News
// 	##########################################################################

// ReqNewsProviders request news providers.
func (client *EClient) ReqNewsProviders() {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_NEWS_PROVIDERS) {
		c.reqNewsProvidersProtoBuf(createNewsProvidersRequestProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_NEWS_PROVIDERS {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support news providers request.", "")
		return
	}

	me := c.newMsgEncoder(1)

	me.encodeMsgID(REQ_NEWS_PROVIDERS)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqNewsProvidersProtoBuf(newsProvidersRequestProto *protobuf.NewsProvidersRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_NEWS_PROVIDERS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(newsProvidersRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqNewsArticle request news article.
func (client *EClient) ReqNewsArticle(reqID int64, providerCode string, articleID string, newsArticleOptions []TagValue) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_NEWS_ARTICLE) {
		c.reqNewsArticleProtoBuf(createNewsArticleRequestProto(reqID, providerCode, articleID, newsArticleOptions))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_NEWS_ARTICLE {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support news article request.", "")
		return
	}

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REQ_NEWS_ARTICLE)
	me.encodeInt64(reqID)
	me.encodeString(providerCode)
	me.encodeString(articleID)

	if c.serverVersion >= MIN_SERVER_VER_NEWS_QUERY_ORIGINS {
		me.encodeTagValues(newsArticleOptions)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqNewsArticleProtoBuf(newsArticleRequestProto *protobuf.NewsArticleRequest) {

	reqID := NO_VALID_ID
	if newsArticleRequestProto.ReqId != nil {
		reqID = int64(*newsArticleRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(5)

	me.encodeMsgID(REQ_NEWS_ARTICLE + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(newsArticleRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqHistoricalNews request historical news.
func (client *EClient) ReqHistoricalNews(reqID int64, contractID int64, providerCode string, startDateTime string, endDateTime string, totalResults int64, historicalNewsOptions []TagValue) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_HISTORICAL_NEWS) {
		c.reqHistoricalNewsProtoBuf(createHistoricalNewsRequestProto(reqID, contractID, providerCode, startDateTime, endDateTime, totalResults, historicalNewsOptions))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_HISTORICAL_NEWS {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support historical news request.", "")
		return
	}

	me := c.newMsgEncoder(8)

	me.encodeMsgID(REQ_HISTORICAL_NEWS)
	me.encodeInt64(reqID)
	me.encodeInt64(contractID)
	me.encodeString(providerCode)
	me.encodeString(startDateTime)
	me.encodeString(endDateTime)
	me.encodeInt64(totalResults)

	if c.serverVersion >= MIN_SERVER_VER_NEWS_QUERY_ORIGINS {
		me.encodeTagValues(historicalNewsOptions)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqHistoricalNewsProtoBuf(historicalNewsRequestProto *protobuf.HistoricalNewsRequest) {

	reqID := NO_VALID_ID
	if historicalNewsRequestProto.ReqId != nil {
		reqID = int64(*historicalNewsRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(8)

	me.encodeMsgID(REQ_HISTORICAL_NEWS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(historicalNewsRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

//	##########################################################################
//	#		Display Groups
// 	##########################################################################

// QueryDisplayGroups request the display groups in TWS.
func (client *EClient) QueryDisplayGroups(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(QUERY_DISPLAY_GROUPS) {
		c.queryDisplayGroupsProtoBuf(createQueryDisplayGroupsRequestProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_LINKING {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support queryDisplayGroups request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(QUERY_DISPLAY_GROUPS)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) queryDisplayGroupsProtoBuf(queryDisplayGroupsRequest *protobuf.QueryDisplayGroupsRequest) {

	reqID := NO_VALID_ID
	if queryDisplayGroupsRequest.ReqId != nil {
		reqID = int64(*queryDisplayGroupsRequest.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(QUERY_DISPLAY_GROUPS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(queryDisplayGroupsRequest)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// SubscribeToGroupEvents subcribes the group events.
// reqId is the unique number associated with the notification.
// groupId is the ID of the group, currently it is a number from 1 to 7.
func (client *EClient) SubscribeToGroupEvents(reqID int64, groupID int) {
	c := client.ready.Load()
	if c.useProtoBuf(SUBSCRIBE_TO_GROUP_EVENTS) {
		c.subscribeToGroupEventsProtoBuf(createSubscribeToGroupEventsRequestProto(reqID, int64(groupID)))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_LINKING {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support subscribeToGroupEvents request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(4)

	me.encodeMsgID(SUBSCRIBE_TO_GROUP_EVENTS)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)
	me.encodeInt(groupID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) subscribeToGroupEventsProtoBuf(subscribeToGroupEventsRequestProto *protobuf.SubscribeToGroupEventsRequest) {

	reqID := NO_VALID_ID
	if subscribeToGroupEventsRequestProto.ReqId != nil {
		reqID = int64(*subscribeToGroupEventsRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(4)

	me.encodeMsgID(SUBSCRIBE_TO_GROUP_EVENTS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(subscribeToGroupEventsRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// UpdateDisplayGroup updates the display group in TWS.
// reqId is the requestId specified in subscribeToGroupEvents().
// contractInfo is the encoded value that uniquely represents the contract in IB.
// Possible values include:
//
//	none = empty selection
//	contractID@exchange - any non-combination contract.
//		Examples: 8314@SMART for IBM SMART; 8314@ARCA for IBM @ARCA.
//	combo = if any combo is selected.
func (client *EClient) UpdateDisplayGroup(reqID int64, contractInfo string) {
	c := client.ready.Load()
	if c.useProtoBuf(UPDATE_DISPLAY_GROUP) {
		c.updateDisplayGroupProtoBuf(createUpdateDisplayGroupRequestProto(reqID, contractInfo))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_LINKING {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support updateDisplayGroup request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(4)

	me.encodeMsgID(UPDATE_DISPLAY_GROUP)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)
	me.encodeString(contractInfo)

	c.enqueue(me.Bytes())
}

func (c *clientSession) updateDisplayGroupProtoBuf(updateDisplayGroupRequestProto *protobuf.UpdateDisplayGroupRequest) {

	reqID := NO_VALID_ID
	if updateDisplayGroupRequestProto.ReqId != nil {
		reqID = int64(*updateDisplayGroupRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(4)

	me.encodeMsgID(UPDATE_DISPLAY_GROUP + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(updateDisplayGroupRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// UnsubscribeFromGroupEvents unsubcribes the display group events.
func (client *EClient) UnsubscribeFromGroupEvents(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(UNSUBSCRIBE_FROM_GROUP_EVENTS) {
		c.unsubscribeFromGroupEventsProtoBuf(createUnsubscribeFromGroupEventsRequestProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_LINKING {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support unsubscribeFromGroupEvents request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(3)

	me.encodeMsgID(UNSUBSCRIBE_FROM_GROUP_EVENTS)
	me.encodeInt(VERSION)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) unsubscribeFromGroupEventsProtoBuf(unsubscribeFromGroupEventsRequestProto *protobuf.UnsubscribeFromGroupEventsRequest) {

	reqID := NO_VALID_ID
	if unsubscribeFromGroupEventsRequestProto.ReqId != nil {
		reqID = int64(*unsubscribeFromGroupEventsRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(UNSUBSCRIBE_FROM_GROUP_EVENTS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(unsubscribeFromGroupEventsRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// VerifyRequest is just for IB's internal use.
// Allows to provide means of verification between the TWS and third party programs.
func (client *EClient) VerifyRequest(apiName string, apiVersion string) {
	c := client.ready.Load()
	if c.useProtoBuf(VERIFY_REQUEST) {
		c.verifyRequestProtoBuf(createVerifyRequestProto(apiName, apiVersion))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_LINKING {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support verification request.", "")
		return
	}

	if c.extraAuth {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), BAD_MESSAGE.Code, BAD_MESSAGE.Msg+
			" Intent to authenticate needs to be expressed during initial connect request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(4)

	me.encodeMsgID(VERIFY_REQUEST)
	me.encodeInt(VERSION)
	me.encodeString(apiName)
	me.encodeString(apiVersion)

	c.enqueue(me.Bytes())
}

func (c *clientSession) verifyRequestProtoBuf(VerifyRequest *protobuf.VerifyRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(4)

	me.encodeMsgID(VERIFY_REQUEST + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(VerifyRequest)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// VerifyMessage is just for IB's internal use.
// Allows to provide means of verification between the TWS and third party programs.
func (client *EClient) VerifyMessage(apiData string) {
	c := client.ready.Load()
	if c.useProtoBuf(VERIFY_MESSAGE) {
		c.verifyMessageProtoBuf(createVerifyMessageRequestProto(apiData))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_LINKING {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support verification request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(2)

	me.encodeMsgID(VERIFY_MESSAGE)
	me.encodeInt(VERSION)
	me.encodeString(apiData)

	c.enqueue(me.Bytes())
}

func (c *clientSession) verifyMessageProtoBuf(verifyMessageRequestProto *protobuf.VerifyMessageRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(4)

	me.encodeMsgID(VERIFY_MESSAGE + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(verifyMessageRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// VerifyAndAuthRequest is just for IB's internal use.
// Allows to provide means of verification between the TWS and third party programs.
func (client *EClient) VerifyAndAuthRequest(apiName string, apiVersion string, opaqueIsvKey string) {
	c := client.ready.Load()
	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_LINKING {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support verification request.", "")
		return
	}

	if c.extraAuth {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+
			" Intent to authenticate needs to be expressed during initial connect request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(4)

	me.encodeMsgID(VERIFY_AND_AUTH_REQUEST)
	me.encodeInt(VERSION)
	me.encodeString(apiName)
	me.encodeString(apiVersion)
	me.encodeString(opaqueIsvKey)

	c.enqueue(me.Bytes())
}

// VerifyAndAuthMessage is just for IB's internal use.
// Allows to provide means of verification between the TWS and third party programs.
func (client *EClient) VerifyAndAuthMessage(apiData string, xyzResponse string) {
	c := client.ready.Load()
	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_LINKING {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support verification request.", "")
		return
	}

	const VERSION = 1

	me := c.newMsgEncoder(4)

	me.encodeMsgID(VERIFY_MESSAGE)
	me.encodeInt(VERSION)
	me.encodeString(apiData)
	me.encodeString(xyzResponse)

	c.enqueue(me.Bytes())
}

// ReqSecDefOptParams requests security definition option parameters.
// reqId the ID chosen for the request underlyingSymbol.
// futFopExchange is the exchange on which the returned options are trading. Can be set to the empty string "" for all exchanges.
// underlyingSecType is the type of the underlying security, i.e. STK.
// underlyingConId is the contract ID of the underlying security.
// Response comes via wrapper.SecurityDefinitionOptionParameter().
func (client *EClient) ReqSecDefOptParams(reqID int64, underlyingSymbol string, futFopExchange string, underlyingSecurityType string, underlyingContractID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_SEC_DEF_OPT_PARAMS) {
		c.reqSecDefOptParamsProtoBuf(createSecDefOptParamsRequestProto(reqID, underlyingSymbol, futFopExchange, underlyingSecurityType, underlyingContractID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_SEC_DEF_OPT_PARAMS_REQ {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support security definition option request.", "")
		return
	}

	me := c.newMsgEncoder(6)

	me.encodeMsgID(REQ_SEC_DEF_OPT_PARAMS)
	me.encodeInt64(reqID)
	me.encodeString(underlyingSymbol)
	me.encodeString(futFopExchange)
	me.encodeString(underlyingSecurityType)
	me.encodeInt64(underlyingContractID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqSecDefOptParamsProtoBuf(secDefOptParamsRequestProto *protobuf.SecDefOptParamsRequest) {

	reqID := NO_VALID_ID
	if secDefOptParamsRequestProto.ReqId != nil {
		reqID = int64(*secDefOptParamsRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(6)

	me.encodeMsgID(REQ_SEC_DEF_OPT_PARAMS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(secDefOptParamsRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqSoftDollarTiers request pre-defined Soft Dollar Tiers.
// This is only supported for registered professional advisors and hedge and mutual funds
// who have configured Soft Dollar Tiers in Account Management.
func (client *EClient) ReqSoftDollarTiers(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_SOFT_DOLLAR_TIERS) {
		c.reqSoftDollarTiersProtoBuf(createSoftDollarTiersRequestProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_SOFT_DOLLAR_TIERS)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqSoftDollarTiersProtoBuf(softDollarTiersRequestProto *protobuf.SoftDollarTiersRequest) {

	reqID := NO_VALID_ID
	if softDollarTiersRequestProto.ReqId != nil {
		reqID = int64(*softDollarTiersRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_SOFT_DOLLAR_TIERS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(softDollarTiersRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqFamilyCodes requests family codes.
func (client *EClient) ReqFamilyCodes() {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_FAMILY_CODES) {
		c.reqFamilyCodesProtoBuf(createFamilyCodesRequestProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_FAMILY_CODES {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support family codes request.", "")
		return
	}

	me := c.newMsgEncoder(1)

	me.encodeMsgID(REQ_FAMILY_CODES)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqFamilyCodesProtoBuf(familyCodesRequestProto *protobuf.FamilyCodesRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(1)

	me.encodeMsgID(REQ_FAMILY_CODES + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(familyCodesRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqMatchingSymbols requests matching symbols.
func (client *EClient) ReqMatchingSymbols(reqID int64, pattern string) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_MATCHING_SYMBOLS) {
		c.reqMatchingSymbolsProtoBuf(createMatchingSymbolsRequestProto(reqID, pattern))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_REQ_MATCHING_SYMBOLS {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support matching symbols request.", "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_MATCHING_SYMBOLS)
	me.encodeInt64(reqID)
	me.encodeString(pattern)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqMatchingSymbolsProtoBuf(matchingSymbolsRequestProto *protobuf.MatchingSymbolsRequest) {

	reqID := NO_VALID_ID
	if matchingSymbolsRequestProto.ReqId != nil {
		reqID = int64(*matchingSymbolsRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_MATCHING_SYMBOLS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(matchingSymbolsRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqCompletedOrders request the completed orders.
// If apiOnly parameter is true, then only completed orders placed from API are requested.
// Result will be delivered via wrapper.CompletedOrder().
func (client *EClient) ReqCompletedOrders(apiOnly bool) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_COMPLETED_ORDERS) {
		c.reqCompletedOrdersProtoBuf(createCompletedOrdersRequestProto(apiOnly))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_COMPLETED_ORDERS)
	me.encodeBool(apiOnly)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqCompletedOrdersProtoBuf(completedOrdersRequestProto *protobuf.CompletedOrdersRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(3)

	me.encodeMsgID(REQ_COMPLETED_ORDERS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(completedOrdersRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqWshMetaData requests WSHE Meta data.
func (client *EClient) ReqWshMetaData(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_WSH_META_DATA) {
		c.reqWshMetaDataProtoBuf(createWshMetaDataRequestProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_WSHE_CALENDAR {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support WSHE Calendar API.", "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_WSH_META_DATA)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqWshMetaDataProtoBuf(wshMetaDataRequestProto *protobuf.WshMetaDataRequest) {

	reqID := NO_VALID_ID
	if wshMetaDataRequestProto.ReqId != nil {
		reqID = int64(*wshMetaDataRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_WSH_META_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(wshMetaDataRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelWshMetaData cancels WSHE Meta data.
func (client *EClient) CancelWshMetaData(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_WSH_META_DATA) {
		c.cancelWshMetaDataProtoBuf(createCancelWshMetaDataProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_WSHE_CALENDAR {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support WSHE Calendar API.", "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_WSH_META_DATA)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelWshMetaDataProtoBuf(cancelWshMetaDataProto *protobuf.CancelWshMetaData) {

	reqID := NO_VALID_ID
	if cancelWshMetaDataProto.ReqId != nil {
		reqID = int64(*cancelWshMetaDataProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_WSH_META_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelWshMetaDataProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqWshEventData requests WSHE Event data.
func (client *EClient) ReqWshEventData(reqID int64, wshEventData WshEventData) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_WSH_EVENT_DATA) {
		c.reqWshEventDataProtoBuf(createWshEventDataRequestProto(reqID, &wshEventData))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_WSHE_CALENDAR {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support WSHE Calendar API.", "")
		return
	}
	if c.serverVersion < MIN_SERVER_VER_WSH_EVENT_DATA_FILTERS &&
		(wshEventData.Filter != "" || wshEventData.FillWatchList || wshEventData.FillPortfolio) {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support WSHE event data filters.", "")
		return
	}
	if c.serverVersion < MIN_SERVER_VER_WSH_EVENT_DATA_FILTERS_DATE &&
		(wshEventData.StartDate != "" || wshEventData.EndDate != "" || wshEventData.TotalLimit != UNSET_INT) {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support WSHE event data date filters.", "")
		return
	}

	me := c.newMsgEncoder(10)

	me.encodeMsgID(REQ_WSH_EVENT_DATA)
	me.encodeInt64(reqID)
	me.encodeInt64(wshEventData.ConID)

	if c.serverVersion >= MIN_SERVER_VER_WSH_EVENT_DATA_FILTERS {
		me.encodeString(wshEventData.Filter)
		me.encodeBool(wshEventData.FillWatchList)
		me.encodeBool(wshEventData.FillPortfolio)
		me.encodeBool(wshEventData.FillCompetitors)
	}

	if c.serverVersion >= MIN_SERVER_VER_WSH_EVENT_DATA_FILTERS_DATE {
		me.encodeString(wshEventData.StartDate)
		me.encodeString(wshEventData.EndDate)
		me.encodeInt64(wshEventData.TotalLimit)
	}

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqWshEventDataProtoBuf(wshEventDataRequestProto *protobuf.WshEventDataRequest) {

	reqID := NO_VALID_ID
	if wshEventDataRequestProto.ReqId != nil {
		reqID = int64(*wshEventDataRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(10)

	me.encodeMsgID(REQ_WSH_EVENT_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(wshEventDataRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelWshEventData cancels WSHE Event data.
func (client *EClient) CancelWshEventData(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(CANCEL_WSH_EVENT_DATA) {
		c.cancelWshEventDataProtoBuf(createCancelWshEventDataProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_WSHE_CALENDAR {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support WSHE Calendar API.", "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_WSH_EVENT_DATA)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) cancelWshEventDataProtoBuf(cancelWshEventDataProto *protobuf.CancelWshEventData) {

	reqID := NO_VALID_ID
	if cancelWshEventDataProto.ReqId != nil {
		reqID = int64(*cancelWshEventDataProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(CANCEL_WSH_EVENT_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelWshEventDataProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqUserInfo requests user info.
func (client *EClient) ReqUserInfo(reqID int64) {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_USER_INFO) {
		c.reqUserInfoProtoBuf(createUserInfoRequestProto(reqID))
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_USER_INFO {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support user info requests.", "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_USER_INFO)
	me.encodeInt64(reqID)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqUserInfoProtoBuf(userInfoRequestProto *protobuf.UserInfoRequest) {

	reqID := NO_VALID_ID
	if userInfoRequestProto.ReqId != nil {
		reqID = int64(*userInfoRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(2)

	me.encodeMsgID(REQ_USER_INFO + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(userInfoRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// ReqCurrentTimeInMillis requests the current system time in milliseconds on the server side.
func (client *EClient) ReqCurrentTimeInMillis() {
	c := client.ready.Load()
	if c.useProtoBuf(REQ_CURRENT_TIME_IN_MILLIS) {
		c.reqCurrentTimeInMillisProtoBuf(createCurrentTimeInMillisRequestProto())
		return
	}

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_CURRENT_TIME_IN_MILLIS {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+" It does not support current time in millis requests", "")
		return
	}

	me := c.newMsgEncoder(1)

	me.encodeMsgID(REQ_CURRENT_TIME_IN_MILLIS)

	c.enqueue(me.Bytes())
}

func (c *clientSession) reqCurrentTimeInMillisProtoBuf(currentTimeInMillisRequestProto *protobuf.CurrentTimeInMillisRequest) {

	if !c.IsConnected() {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	me := c.newMsgEncoder(1)

	me.encodeMsgID(REQ_CURRENT_TIME_IN_MILLIS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(currentTimeInMillisRequestProto)
	if err != nil {
		c.wrapper.Error(NO_VALID_ID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelContractData cancels contract data request.
func (client *EClient) CancelContractData(reqID int64) {
	c := client.ready.Load()
	c.cancelContractDataProtoBuf(createCancelContractDataProto(reqID))
}

func (c *clientSession) cancelContractDataProtoBuf(cancelContractDataProto *protobuf.CancelContractData) {
	reqID := NO_VALID_ID
	if cancelContractDataProto.ReqId != nil {
		reqID = int64(*cancelContractDataProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_CANCEL_CONTRACT_DATA {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support contract data cancels.", "")
		return
	}

	me := c.newMsgEncoder(1)

	me.encodeMsgID(CANCEL_CONTRACT_DATA + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelContractDataProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

// CancelHistoricalTicks cancels historical ticks request.
func (client *EClient) CancelHistoricalTicks(reqID int64) {
	c := client.ready.Load()
	c.cancelHistoricalTicksProtoBuf(createCancelHistoricalTicksProto(reqID))
}

func (c *clientSession) cancelHistoricalTicksProtoBuf(cancelHistoricalTicksProto *protobuf.CancelHistoricalTicks) {
	reqID := NO_VALID_ID
	if cancelHistoricalTicksProto.ReqId != nil {
		reqID = int64(*cancelHistoricalTicksProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_CANCEL_CONTRACT_DATA {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support historical ticks cancels.", "")
		return
	}

	me := c.newMsgEncoder(1)

	me.encodeMsgID(CANCEL_HISTORICAL_TICKS + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(cancelHistoricalTicksProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

func (client *EClient) ReqConfigProtoBuf(configRequestProto *protobuf.ConfigRequest) {
	c := client.ready.Load()
	reqID := NO_VALID_ID
	if configRequestProto.ReqId != nil {
		reqID = int64(*configRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_CONFIG {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support config requests.", "")
		return
	}

	me := c.newMsgEncoder(1)

	me.encodeMsgID(REQ_CONFIG + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(configRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}

func (client *EClient) UpdateConfigProtoBuf(updateConfigRequestProto *protobuf.UpdateConfigRequest) {
	c := client.ready.Load()
	reqID := NO_VALID_ID
	if updateConfigRequestProto.ReqId != nil {
		reqID = int64(*updateConfigRequestProto.ReqId)
	}

	if !c.IsConnected() {
		c.wrapper.Error(reqID, currentTimeMillis(), NOT_CONNECTED.Code, NOT_CONNECTED.Msg, "")
		return
	}

	if c.serverVersion < MIN_SERVER_VER_UPDATE_CONFIG {
		c.wrapper.Error(reqID, currentTimeMillis(), UPDATE_TWS.Code, UPDATE_TWS.Msg+"  It does not support update config requests.", "")
		return
	}

	me := c.newMsgEncoder(1)

	me.encodeMsgID(UPDATE_CONFIG + PROTOBUF_MSG_ID)

	msg, err := proto.Marshal(updateConfigRequestProto)
	if err != nil {
		c.wrapper.Error(reqID, currentTimeMillis(), ERROR_ENCODING_PROTOBUF.Code, ERROR_ENCODING_PROTOBUF.Msg+err.Error(), "")
		return
	}

	me.encodeProto(msg)

	c.enqueue(me.Bytes())
}
