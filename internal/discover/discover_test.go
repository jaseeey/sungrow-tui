package discover

import (
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"slices"
	"testing"
)

func TestNetworkOf(t *testing.T) {
	for address, want := range map[string]string{
		"192.168.1.5/24": "192.168.1.0/24",
		"192.168.5.9/22": "192.168.4.0/22",
		"10.1.2.3/8":     "10.1.2.0/24",
		"10.1.2.3/32":    "10.1.2.3/32",
		"8.8.8.8/24":     "",
		"100.64.1.2/10":  "",
		"169.254.1.2/16": "",
		"fd00::1/64":     "",
		"not an address": "",
	} {
		got, isUsable := networkOf(address)
		if isUsable != (want != "") || isUsable && got.String() != want {
			t.Errorf("networkOf(%q) = %v, %v, want %q", address, got, isUsable, want)
		}
	}
}

func TestScanFindsOnlyInverters(t *testing.T) {
	port := device(t, "127.0.0.10:0", "A2340000001")
	same := func(host string) string { return netip.AddrPortFrom(netip.MustParseAddr(host), uint16(port)).String() }
	device(t, same("127.0.0.9"), "A2340000002")
	device(t, same("127.0.0.11"), "")
	device(t, same("127.0.0.12"), "\x01\x02 meter")
	found := Scan([]netip.Prefix{netip.MustParsePrefix("127.0.0.8/29")}, port, 1)
	want := []Inverter{{"127.0.0.9", "A2340000002"}, {"127.0.0.10", "A2340000001"}}
	if len(found) != 2 || found[0] != want[0] || found[1] != want[1] {
		t.Errorf("found %v, want %v", found, want)
	}
}

func TestReadSerialFailsWhenNothingAnswers(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if serial, err := ReadSerial("127.0.0.1", port, 1); err == nil {
		t.Errorf("ReadSerial = %q, want an error when nothing answers", serial)
	}
}

func TestWithRouter(t *testing.T) {
	port := device(t, "127.0.5.1:0", "")
	device(t, netip.AddrPortFrom(netip.MustParseAddr("127.0.7.254"), uint16(port)).String(), "")
	silent := netip.MustParsePrefix("192.0.2.0/24") // reserved, so nothing is there
	here, there := netip.MustParsePrefix("127.0.5.0/24"), netip.MustParsePrefix("127.0.7.0/24")
	want := []netip.Prefix{here, there}
	if got := withRouter([]netip.Prefix{here, silent, there}, port); !slices.Equal(got, want) {
		t.Errorf("networks = %v, want %v", got, want)
	}
	var many []netip.Prefix
	for n := range byte(mostNetworks + 1) {
		many = append(many, netip.PrefixFrom(netip.AddrFrom4([4]byte{127, 1, n, 0}), 24)) // which all refuse
	}
	if got := withRouter(many[:2], port); len(got) != 2 {
		t.Errorf("networks = %v, want both, as a refusal is an answer", got)
	}
	if got := withRouter(many, port); got != nil {
		t.Errorf("networks = %v, want none when everything answers", got)
	}
}

// device answers every Modbus read with the same text, or with a refusal when there is none.
func device(t *testing.T, address, text string) int {
	t.Helper()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Skipf("cannot listen on %s: %v", address, err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go answer(conn, text)
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

func answer(conn net.Conn, text string) {
	defer conn.Close()
	for {
		request := make([]byte, 12)
		if _, err := io.ReadFull(conn, request); err != nil {
			return
		}
		body := []byte{request[6], request[7] | 0x80, 2}
		if text != "" {
			registers := make([]byte, 2*binary.BigEndian.Uint16(request[10:]))
			copy(registers, text)
			body = append([]byte{request[6], request[7], byte(len(registers))}, registers...)
		}
		reply := binary.BigEndian.AppendUint16(append([]byte{}, request[:4]...), uint16(len(body)))
		if _, err := conn.Write(append(reply, body...)); err != nil {
			return
		}
	}
}
