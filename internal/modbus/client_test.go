package modbus

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeServer answers each request through handle; a nil reply means silence and an empty one hangs up.
type fakeServer struct {
	net.Listener
	conns atomic.Int32
	reqs  atomic.Int32
}

func (s *fakeServer) serve(conn net.Conn, handle func(int32, []byte) []byte) {
	defer conn.Close()
	for {
		req := make([]byte, 12)
		if _, err := io.ReadFull(conn, req); err != nil {
			return
		}
		pdu := handle(s.reqs.Add(1), req)
		if pdu == nil {
			continue
		}
		if len(pdu) == 0 {
			return
		}
		resp := append([]byte{req[0], req[1], 0, 0, 0, 0, req[6]}, pdu...)
		binary.BigEndian.PutUint16(resp[4:], uint16(len(pdu)+1))
		conn.Write(resp)
	}
}

func TestUnsupportedRegisterKeepsConnection(t *testing.T) {
	s, c := startServer(t, func(_ int32, req []byte) []byte { return []byte{req[7] | 0x80, 2} })
	for i := 0; i < 2; i++ {
		if _, err := c.ReadInput(1, 1); err == nil {
			t.Fatal("want a Modbus exception")
		}
	}
	if s.conns.Load() != 1 || s.reqs.Load() != 2 {
		t.Errorf("%d connections and %d requests, want 1 and 2", s.conns.Load(), s.reqs.Load())
	}
}

func TestDroppedConnectionIsRetriedOnce(t *testing.T) {
	s, c := startServer(t, func(n int32, req []byte) []byte {
		if n == 1 {
			return []byte{}
		}
		return echo(req)
	})
	b, err := c.ReadInput(7, 1)
	if err != nil || binary.BigEndian.Uint16(b) != 7 {
		t.Fatalf("ReadInput(7, 1) = %v, err %v, want register value 7", b, err)
	}
	if s.conns.Load() != 2 {
		t.Errorf("%d connections, want 2", s.conns.Load())
	}
}

func TestWriteSendsOneRegister(t *testing.T) {
	var got []byte
	_, c := startServer(t, func(_ int32, req []byte) []byte {
		got = append([]byte{}, req[7:12]...)
		return got
	})
	if err := c.WriteHolding(13050, 0xBB); err != nil {
		t.Fatal(err)
	}
	if want := []byte{6, 0x32, 0xFA, 0, 0xBB}; string(got) != string(want) {
		t.Errorf("sent % x, want % x", got, want)
	}
}

func TestRefusedWriteIsAnError(t *testing.T) {
	_, c := startServer(t, func(_ int32, req []byte) []byte { return []byte{req[7] | 0x80, 2} })
	if err := c.WriteHolding(13050, 0xBB); err == nil {
		t.Error("want a Modbus exception")
	}
}

func TestSilentInverterTimesOutThenRecovers(t *testing.T) {
	_, c := startServer(t, func(n int32, req []byte) []byte {
		if n == 1 {
			return nil
		}
		return echo(req)
	})
	start := time.Now()
	if _, err := c.ReadInput(1, 1); err == nil {
		t.Fatal("want a timeout")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("timed out after %v, want about 0.8s", d)
	}
	if _, err := c.ReadInput(1, 1); err != nil {
		t.Errorf("next read should recover: %v", err)
	}
}

func TestUnreachableInverterReturnsErrConnect(t *testing.T) {
	s, c := startServer(t, func(_ int32, _ []byte) []byte { return []byte{} })
	s.Close()
	if _, err := c.ReadInput(1, 1); !errors.Is(err, ErrConnect) {
		t.Errorf("err = %v, want ErrConnect", err)
	}
}

func TestFailedConnectLeavesNoConnectionOpen(t *testing.T) {
	_, c := startServer(t, func(_ int32, req []byte) []byte { return echo(req) })
	c.dialTimeout = -250 * time.Millisecond // expire during the settling delay, after the dial succeeds
	if err := c.Connect(); !errors.Is(err, ErrConnect) {
		t.Fatalf("err = %v, want ErrConnect", err)
	}
	c.dialTimeout = time.Second
	start := time.Now()
	if err := c.Connect(); err != nil || time.Since(start) < c.handler.ConnectDelay {
		t.Errorf("reconnected in %v without settling, err = %v", time.Since(start), err)
	}
}

func TestInverterLostMidReadReturnsErrConnect(t *testing.T) {
	var s *fakeServer
	ready := make(chan struct{})
	s, c := startServer(t, func(_ int32, _ []byte) []byte {
		<-ready
		s.Close()
		return []byte{}
	})
	close(ready)
	done := make(chan error, 1)
	go func() {
		_, err := c.ReadInput(1, 1)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrConnect) {
			t.Errorf("err = %v, want ErrConnect", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("read never returned")
	}
}

func TestConcurrentReadsAndClose(t *testing.T) {
	_, c := startServer(t, func(n int32, req []byte) []byte {
		if n%5 == 0 {
			return []byte{req[7] | 0x80, 2}
		}
		return echo(req)
	})
	var wg sync.WaitGroup
	for i := uint16(0); i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if b, err := c.ReadInput(i, 1); err == nil && binary.BigEndian.Uint16(b) != i {
					t.Errorf("read %d returned %v", i, b)
				}
			}
		}()
	}
	c.Close()
	wg.Wait()
}

func startServer(t *testing.T, handle func(n int32, req []byte) []byte) (*fakeServer, *TCPClient) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeServer{Listener: l}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			s.conns.Add(1)
			go s.serve(conn, handle)
		}
	}()
	c := NewTCPClient("127.0.0.1", l.Addr().(*net.TCPAddr).Port, 1, time.Second, 500*time.Millisecond)
	t.Cleanup(func() { c.Close() })
	return s, c
}

// echo replies with every register holding its own address.
func echo(req []byte) []byte {
	addr, qty := binary.BigEndian.Uint16(req[8:]), binary.BigEndian.Uint16(req[10:])
	pdu := []byte{req[7], byte(qty * 2)}
	for i := uint16(0); i < qty; i++ {
		pdu = binary.BigEndian.AppendUint16(pdu, addr+i)
	}
	return pdu
}
