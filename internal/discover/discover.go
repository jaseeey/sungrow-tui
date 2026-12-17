// Package discover finds Sungrow inverters on the local network. It only reads from the devices it finds.
package discover

import (
	"errors"
	"fmt"
	"iter"
	"maps"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/jaseeey/sungrow-tui/internal/modbus"
	"github.com/jaseeey/sungrow-tui/internal/sungrow"
)

const (
	dialTimeout   = 2 * time.Second // the system sends a lost first packet again after a second
	answerTimeout = 3 * time.Second
	atOnce        = 256
	routerPort    = 80
	mostNetworks  = 16
	widestBits    = 22 // of a network that is scanned whole, which is about 1,000 addresses
	nearbyBits    = 24 // scanned around this computer when its network is wider
)

// virtual networks belong to containers and virtual machines on this computer.
var virtual = regexp.MustCompile(`^(docker|br-[0-9a-f]{12}$|veth|virbr|vmnet|vboxnet|podman)`)

var serialFormat = regexp.MustCompile(`^[A-Z0-9]{6,20}$`)

// Inverter is one that answered with its serial number.
type Inverter struct {
	Host   string
	Serial string
}

// Networks lists the private networks this computer is on. Only the part around this computer is listed of a large one.
func Networks() ([]netip.Prefix, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("cannot list the network connections: %w", err)
	}
	var networks []netip.Prefix
	for _, i := range interfaces {
		isPhysical := i.Flags&(net.FlagLoopback|net.FlagPointToPoint) == 0 && !virtual.MatchString(i.Name)
		if i.Flags&net.FlagRunning == 0 || !isPhysical {
			continue
		}
		addresses, err := i.Addrs()
		if err != nil {
			continue // it may have gone since it was listed, and the others can still be scanned
		}
		for _, address := range addresses {
			network, isUsable := networkOf(address.String())
			if isUsable && !slices.Contains(networks, network) {
				networks = append(networks, network)
			}
		}
	}
	return networks, nil
}

// networkOf returns the network to scan for an address such as 192.168.1.5/24.
func networkOf(address string) (netip.Prefix, bool) {
	p, err := netip.ParsePrefix(address)
	if err != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() {
		return netip.Prefix{}, false
	}
	if p.Bits() < widestBits {
		p = netip.PrefixFrom(p.Addr(), nearbyBits)
	}
	return p.Masked(), true
}

// ParseNetwork reads a network to scan, such as 192.168.1.0/24.
func ParseNetwork(text string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(text)
	if err != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || p.Bits() < widestBits {
		return netip.Prefix{}, fmt.Errorf("%s is not a home network of up to 1,024 addresses, such as 192.168.1.0/24", text)
	}
	return p.Masked(), nil
}

// OtherNetworks looks for home networks that this computer reaches through its router, by trying the addresses that
// routers usually have in each 192.168.x.0/24. It leaves out the known ones.
func OtherNetworks(known []netip.Prefix) []netip.Prefix {
	var candidates []netip.Prefix
	for n := range 256 {
		network := netip.PrefixFrom(netip.AddrFrom4([4]byte{192, 168, byte(n), 0}), 24)
		if !slices.ContainsFunc(known, network.Overlaps) {
			candidates = append(candidates, network)
		}
	}
	return withRouter(candidates, routerPort)
}

func withRouter(candidates []netip.Prefix, port int) []netip.Prefix {
	var routers []netip.Addr
	for _, network := range candidates {
		first := network.Addr().As4()
		for _, last := range []byte{1, 254} {
			routers = append(routers, netip.AddrFrom4([4]byte{first[0], first[1], first[2], last}))
		}
	}
	isThere := askAll(slices.Values(routers), func(address netip.Addr) (bool, bool) {
		conn, err := net.DialTimeout("tcp", netip.AddrPortFrom(address, uint16(port)).String(), dialTimeout)
		if err == nil {
			conn.Close()
		}
		return true, err == nil || errors.Is(err, syscall.ECONNREFUSED) // a refusal is an answer too
	})
	networks := slices.DeleteFunc(candidates, func(network netip.Prefix) bool {
		return !slices.ContainsFunc(routers, func(r netip.Addr) bool { return isThere[r] && network.Contains(r) })
	})
	if len(networks) > mostNetworks {
		return nil // something, such as a VPN, answers for addresses that are not there
	}
	return networks
}

// Scan asks every address of the networks for a serial number, and returns the inverters in address order.
func Scan(networks []netip.Prefix, port int, unitID uint8) []Inverter {
	addresses := func(yield func(netip.Addr) bool) {
		for _, network := range networks {
			for address := network.Addr(); network.Contains(address); address = address.Next() {
				if !yield(address) {
					return
				}
			}
		}
	}
	serials := askAll(addresses, func(address netip.Addr) (string, bool) {
		serial, err := ReadSerial(address.String(), port, unitID)
		return serial, err == nil
	})
	var inverters []Inverter
	for _, address := range slices.SortedFunc(maps.Keys(serials), netip.Addr.Compare) {
		inverters = append(inverters, Inverter{Host: address.String(), Serial: serials[address]})
	}
	return inverters
}

// askAll asks many addresses at once and returns what those that answered said.
func askAll[T any](addresses iter.Seq[netip.Addr], ask func(netip.Addr) (T, bool)) map[netip.Addr]T {
	var wg sync.WaitGroup
	var mu sync.Mutex
	answers := map[netip.Addr]T{}
	slots := make(chan struct{}, atOnce)
	for address := range addresses {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			if answer, hasAnswered := ask(address); hasAnswered {
				mu.Lock()
				defer mu.Unlock()
				answers[address] = answer
			}
		}()
	}
	wg.Wait()
	return answers
}

// ReadSerial returns the serial number of the inverter at an address, or an error when it is something else.
func ReadSerial(host string, port int, unitID uint8) (string, error) {
	client := modbus.NewTCPClient(host, port, unitID, dialTimeout, answerTimeout)
	defer client.Close()
	serial, err := (&sungrow.Reader{C: client}).ReadSerial()
	if err != nil {
		return "", err
	}
	if !serialFormat.MatchString(serial) {
		return "", errors.New("the device did not answer with a Sungrow serial number")
	}
	return serial, nil
}
