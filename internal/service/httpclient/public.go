package httpclient

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
)

// ErrPrivate means that a link leads to an address outside the public internet.
var ErrPrivate error = privateError{}

type privateError struct{}

func (privateError) Error() string     { return "tujuan bukan alamat internet publik" }
func (privateError) LogReason() string { return "alamat privat" }

// notPublic adds to what netip knows about private and special addresses.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // Shared address space, used by Tailscale.
	netip.MustParsePrefix("192.0.0.0/24"),  // IETF protocols.
	netip.MustParsePrefix("198.18.0.0/15"), // Benchmarks.
	netip.MustParsePrefix("240.0.0.0/4"),   // Reserved.
	netip.MustParsePrefix("fec0::/10"),     // Private before fc00::/7.
	netip.MustParsePrefix("2001:db8::/32"), // Documentation.
	// The rest carries an IPv4 address, which can be a private one.
	netip.MustParsePrefix("64:ff9b::/96"), // NAT64.
	netip.MustParsePrefix("2001::/32"),    // Teredo.
	netip.MustParsePrefix("2002::/16"),    // 6to4.
}

// Resolver looks up the addresses of a host, like net.DefaultResolver.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Public returns a copy of client, which must have a plain *http.Transport,
// that only connects to the internet. Links from other people and services need
// it: the bot itself also reaches its own computer and the devices at home.
func Public(client *http.Client, resolver Resolver) *http.Client {
	transport := client.Transport.(*http.Transport).Clone()
	transport.Proxy = nil // It would look the host up by itself.
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		addrs, err := publicAddresses(ctx, host, resolver)
		if err != nil {
			return nil, err
		}
		// Another lookup could give another answer, so connect to these.
		var conn net.Conn
		for _, addr := range addrs {
			if conn, err = dial(ctx, network, net.JoinHostPort(addr.Unmap().String(), port)); err == nil {
				return conn, nil
			}
		}
		return nil, err
	}
	public := *client
	public.Transport = transport
	return &public
}

// CheckPublic tells before a request whether Public would refuse u.
func CheckPublic(ctx context.Context, u *url.URL, resolver Resolver) error {
	_, err := publicAddresses(ctx, u.Hostname(), resolver)
	return err
}

// publicAddresses resolves host. One private address spoils all of them.
func publicAddresses(ctx context.Context, host string, resolver Resolver) ([]netip.Addr, error) {
	var addrs []netip.Addr
	if addr, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{addr}
	} else if addrs, err = resolver.LookupNetIP(ctx, "ip", host); err != nil {
		return nil, err
	}
	if len(addrs) == 0 || slices.ContainsFunc(addrs, private) {
		return nil, ErrPrivate
	}
	return addrs, nil
}

func private(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	return !addr.IsGlobalUnicast() || addr.IsPrivate() ||
		slices.ContainsFunc(notPublic, func(network netip.Prefix) bool { return network.Contains(addr) })
}
