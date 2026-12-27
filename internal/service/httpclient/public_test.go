package httpclient

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"testing"
)

// names is a Resolver with fixed answers. Like Go's own, it writes IPv4 as IPv6.
type names map[string][]string

func (n names) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	found, ok := n[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	addrs := make([]netip.Addr, len(found))
	for i, addr := range found {
		addrs[i] = netip.AddrFrom16(netip.MustParseAddr(addr).As16())
	}
	return addrs, nil
}

// publicClient returns a client whose connections all end at a local server
// running handler, and the addresses it connected to.
func publicClient(t *testing.T, resolver Resolver, handler http.HandlerFunc) (*http.Client, *[]string) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	var dialed []string
	return Public(&http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			dialed = append(dialed, address)
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
	}}, resolver), &dialed
}

func TestPublicReachesOnlyTheInternet(t *testing.T) {
	resolver := names{
		"example.com":    {"93.184.215.14", "2606:2800:21f:cb07:6820:80da:af6b:8b2c"},
		"home.test":      {"192.168.1.10"},
		"half-home.test": {"93.184.215.14", "192.168.1.10"},
		"empty.test":     {},
		"localhost":      {"127.0.0.1", "::1"},
	}
	for host, want := range map[string]bool{
		"example.com": true, "93.184.215.14": true, "[2606:2800:21f:cb07:6820:80da:af6b:8b2c]": true,
		"100.63.255.255": true, "100.128.0.0": true, "172.32.0.1": true, "[::ffff:93.184.215.14]": true,

		"home.test": false, "half-home.test": false, "empty.test": false, "unknown.test": false, "localhost": false,
		"127.0.0.1": false, "127.9.9.9": false, "0.0.0.0": false, "0.1.2.3": false, "10.0.0.1": false, "172.16.0.1": false,
		"192.168.1.10": false, "169.254.169.254": false, "100.64.0.1": false, "100.100.100.200": false, "100.127.255.255": false,
		"192.0.0.1": false, "198.18.0.1": false, "224.0.0.1": false, "255.255.255.255": false, "240.0.0.1": false,
		"[::1]": false, "[::]": false, "[::ffff:127.0.0.1]": false, "[::ffff:192.168.1.10]": false, "[fe80::1]": false,
		"[fe80::1%25eth0]": false, "[fd7a:115c:a1e0::1]": false, "[fec0::1]": false, "[ff02::1]": false,
		// These carry an IPv4 address: 127.0.0.1 through NAT64 and 6to4.
		"[64:ff9b::7f00:1]": false, "[2002:7f00:1::1]": false, "[2002:7f00:1::1%25eth0]": false,
	} {
		requests := 0
		client, _ := publicClient(t, resolver, func(http.ResponseWriter, *http.Request) { requests++ })
		u, err := url.Parse("http://" + host + "/a.png")
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Get(u.String())
		if err == nil {
			resp.Body.Close()
		}
		if allowed := err == nil && requests == 1; allowed != want || !want && requests != 0 {
			t.Errorf("%s: err = %v after %d requests, want allowed = %t", u, err, requests, want)
		}
		check := CheckPublic(t.Context(), u, resolver)
		if (check == nil) != want {
			t.Errorf("CheckPublic(%s) = %v, want allowed = %t", u, check, want)
		}
		if known := host != "unknown.test"; !want && (errors.Is(err, ErrPrivate) != known || errors.Is(check, ErrPrivate) != known) {
			t.Errorf("%s: err = %v and %v, want ErrPrivate = %t", u, err, check, known)
		}
	}
}

func TestPublicRefusesRedirectsToPrivateAddresses(t *testing.T) {
	var paths []string
	client, _ := publicClient(t, names{"home.test": {"100.64.0.1"}}, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/public":
			http.Redirect(w, r, "http://93.184.215.15/end", http.StatusFound)
		case "/address":
			http.Redirect(w, r, "http://127.0.0.1/end", http.StatusFound)
		case "/name":
			http.Redirect(w, r, "http://home.test/end", http.StatusFound)
		}
	})
	for path, want := range map[string][]string{"/public": {"/public", "/end"}, "/address": {"/address"}, "/name": {"/name"}} {
		paths = nil
		resp, err := client.Get("http://93.184.215.14" + path)
		if err == nil {
			resp.Body.Close()
		}
		if !slices.Equal(paths, want) || (err == nil) != (len(want) == 2) {
			t.Errorf("%s: requests %q, err = %v; want %q", path, paths, err, want)
		}
	}
}

// Looking the name up again to connect could give another answer than the one
// that was checked.
func TestPublicConnectsToTheAddressItChecked(t *testing.T) {
	client, dialed := publicClient(t, names{"example.com": {"93.184.215.14"}}, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Host)
	})
	resp, err := client.Get("http://example.com/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, _ := io.ReadAll(resp.Body); string(body) != "example.com" {
		t.Errorf("Host = %q", body)
	}
	if want := []string{"93.184.215.14:80"}; !slices.Equal(*dialed, want) {
		t.Errorf("connected to %q, want %q", *dialed, want)
	}
}

func TestPublicTriesEveryAddress(t *testing.T) {
	dead := errors.New("host unreachable")
	var dialed []string
	client := Public(&http.Client{Transport: &http.Transport{DialContext: func(_ context.Context, _, address string) (net.Conn, error) {
		dialed = append(dialed, address)
		return nil, dead
	}}}, names{"example.com": {"93.184.215.14", "93.184.215.15"}})
	if _, err := client.Get("http://example.com/"); !errors.Is(err, dead) {
		t.Errorf("err = %v, want %v", err, dead)
	}
	if want := []string{"93.184.215.14:80", "93.184.215.15:80"}; !slices.Equal(dialed, want) {
		t.Errorf("connected to %q, want %q", dialed, want)
	}
}

func TestPublicLeavesTheOriginalClientAlone(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	client := New("", 0).HTTP
	public := Public(client, net.DefaultResolver)
	if resp, err := public.Get(server.URL); err == nil {
		resp.Body.Close()
		t.Error("reached a server on this computer")
	}
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}
