package modbus

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	gx "github.com/grid-x/modbus"
)

// ErrConnect reports that no connection to the inverter could be opened.
var ErrConnect = errors.New("cannot connect to inverter")

type Client interface {
	ReadInput(addr, qty uint16) ([]byte, error)
	ReadHolding(addr, qty uint16) ([]byte, error)
	Close() error
}

// TCPClient reads registers over one Modbus TCP connection, opening it on demand. It is safe for concurrent use.
type TCPClient struct {
	dialTimeout time.Duration
	mu          sync.Mutex // held for a whole read, so a retry cannot close a connection another read is using
	handler     *gx.TCPClientHandler
	client      gx.Client
}

func NewTCPClient(host string, port int, unitID byte, dialTimeout, respTimeout time.Duration) *TCPClient {
	h := gx.NewTCPClientHandler(fmt.Sprintf("%s:%d", host, port))
	h.SlaveID = unitID
	h.Timeout = respTimeout
	h.ConnectDelay = 300 * time.Millisecond // the inverter drops requests sent straight after connecting
	return &TCPClient{dialTimeout: dialTimeout, handler: h, client: gx.NewClient(h)}
}

func (c *TCPClient) Connect() error {
	ctx, cancel := context.WithTimeout(context.Background(), c.dialTimeout+c.handler.ConnectDelay)
	defer cancel()
	if err := c.handler.Connect(ctx); err != nil {
		_ = c.handler.Close() // the deadline can pass after the dial, leaving the socket open
		return fmt.Errorf("%w: %w", ErrConnect, err)
	}
	return nil
}

func (c *TCPClient) ReadInput(addr, qty uint16) ([]byte, error) {
	return c.read(c.client.ReadInputRegisters, addr, qty)
}

func (c *TCPClient) ReadHolding(addr, qty uint16) ([]byte, error) {
	return c.read(c.client.ReadHoldingRegisters, addr, qty)
}

type readFunc func(ctx context.Context, addr, qty uint16) ([]byte, error)

// read retries once when the connection was dropped, which is normal after an idle spell. Timeouts are left to the
// caller's next poll so that an offline inverter is reported promptly.
func (c *TCPClient) read(fn readFunc, addr, qty uint16) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := c.attempt(fn, addr, qty)
	if err == nil || isException(err) || isTimeout(err) || errors.Is(err, ErrConnect) {
		return b, err
	}
	return c.attempt(fn, addr, qty)
}

// attempt reads once and closes the connection on any failure other than a Modbus exception.
func (c *TCPClient) attempt(fn readFunc, addr, qty uint16) ([]byte, error) {
	if err := c.Connect(); err != nil {
		return nil, err
	}
	b, err := fn(context.Background(), addr, qty)
	if err != nil && !isException(err) {
		_ = c.handler.Close()
	}
	return b, err
}

// isException reports whether the inverter answered but refused the request, so the connection is still good.
func isException(err error) bool {
	var exception *gx.Error
	return errors.As(err, &exception)
}

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func (c *TCPClient) Close() error {
	return c.handler.Close()
}

// To0Based converts a 1-based register address from documentation to the 0-based address used by libraries.
func To0Based(oneBased uint16) uint16 {
	if oneBased == 0 {
		return 0
	}
	return oneBased - 1
}
