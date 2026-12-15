package pix

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"pixfake/wallet/internal/jws"
)

func TestCDefense_JkuOnAnotherHostRefused(t *testing.T) {
	victim, victimLoc := newLocation(t)
	attacker, _ := newLocation(t)
	attackerSigner, err := jws.NewSigner(attacker.srv.URL + "/jwks")
	if err != nil {
		t.Fatal(err)
	}
	attacker.signer = attackerSigner
	victim.signer = attackerSigner
	victim.payload = cobJSON
	attacker.hits.Store(0)

	_, _, err = NewLocationClient("http").ReadCharge(context.Background(), victimLoc)

	if !errors.Is(err, ErrChargeInvalid) {
		t.Fatalf("err = %v; want ErrChargeInvalid", err)
	}
	if n := attacker.hits.Load(); n != 0 {
		t.Fatalf("the attacker's JWKS was fetched %d times; want 0", n)
	}
}

func TestCDefense_UserinfoAndBackslashTricksNeverReachTheNetwork(t *testing.T) {
	l, loc := newLocation(t)
	l.payload = cobJSON
	host, _, _ := strings.Cut(loc, "/")
	for _, tricky := range []string{
		"127.0.0.1:9090@" + host + "/x",
		host + "@127.0.0.1:9090/x",
		host + "\\@127.0.0.1:9090/x",
		"127.0.0.1:9090\\@" + host + "/x",
		"127.0.0.1#@" + host + "/x",
		"127.0.0.1?@" + host + "/x",
		host + "%00@127.0.0.1/x",
	} {
		t.Run(tricky, func(t *testing.T) {
			_, _, err := NewLocationClient("http").ReadCharge(context.Background(), tricky)
			if !errors.Is(err, ErrChargeInvalid) {
				t.Fatalf("err = %v; want ErrChargeInvalid", err)
			}
		})
	}
	if n := l.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the location server", n)
	}
}

func TestCDefense_HostCaseAndTrailingDotAreHandledLikeThePlainHost(t *testing.T) {
	c := NewLocationClient("http")
	tests := map[string]bool{
		"localhost:8080/x":  true,
		"LOCALHOST:8080/x":  true,
		"example.com/x":     true,
		"Example.COM/x":     true,
		"[::1]:8080/x":      true,
		"127.0.0.1:8080/x":  true,
		"127.0.0.1.:8080/x": false,
		"example.com./x":    false,
	}
	for location, accepted := range tests {
		t.Run(location, func(t *testing.T) {
			if _, err := c.locationURL(location); (err == nil) != accepted {
				t.Fatalf("locationURL(%q) error = %v; accepted should be %v", location, err, accepted)
			}
		})
	}
}

func TestCDefense_TheHTTPSClientRefusesNonPublicAddresses(t *testing.T) {
	c := NewLocationClient("https")
	for _, location := range []string{
		"127.0.0.1:5434/x", "localhost:9090/x", "[::1]:3000/x", "[::ffff:127.0.0.1]:80/x", "169.254.169.254/x", "[fe80::1]:80/x",
		"10.0.0.1/x", "172.16.0.1/x", "192.168.0.1/x", "[fc00::1]:80/x", "100.64.0.1/x", "0.0.0.0:80/x", "224.0.0.1/x",
	} {
		t.Run(location, func(t *testing.T) {
			_, _, err := c.ReadCharge(context.Background(), location)

			if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "is not a public one") {
				t.Fatalf("ReadCharge(%q) = %v; want the connection refused as non-public", location, err)
			}
		})
	}
}

func TestCDefense_TheHTTPSClientNeverReachesALoopbackLocation(t *testing.T) {
	l, loc := newLocation(t)
	l.payload = cobJSON
	l.hits.Store(0)

	_, _, err := NewLocationClient("https").ReadCharge(context.Background(), loc)

	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v; want ErrUnavailable", err)
	}
	if n := l.hits.Load(); n != 0 {
		t.Fatalf("the loopback location got %d requests", n)
	}
}

func TestCDefense_TheLocalModeStillReachesTheMocksOnLoopback(t *testing.T) {
	l, loc := newLocation(t)
	l.payload = cobJSON
	host, _, err := net.SplitHostPort(strings.TrimSuffix(strings.SplitN(loc, "/", 2)[0], "/"))
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		t.Fatalf("the test location is not on loopback: %q, %v", loc, err)
	}

	_, _, err = NewLocationClient("http").ReadCharge(context.Background(), loc)

	if err != nil {
		t.Fatal(err)
	}
	if n := l.hits.Load(); n == 0 {
		t.Fatal("the wallet did not request the loopback location")
	}
}

func TestCDefense_OnlyPublicAddressesPass(t *testing.T) {
	for address, public := range map[string]bool{
		"8.8.8.8": true, "1.1.1.1": true, "93.184.216.34": true, "2606:4700:4700::1111": true,
		"127.0.0.1": false, "127.255.255.254": false, "::1": false, "::ffff:127.0.0.1": false, "10.255.255.255": false,
		"172.31.255.255": false, "192.168.1.1": false, "169.254.169.254": false, "100.127.255.255": false, "0.0.0.0": false,
		"::": false, "fc00::1": false, "fe80::1": false, "ff02::1": false, "224.0.0.251": false, "100.128.0.1": true,
	} {
		if got := !nonPublic(net.ParseIP(address)); got != public {
			t.Errorf("%s public = %v, want %v", address, got, public)
		}
	}
	if err := refuseNonPublic("tcp", "not-an-address", nil); err == nil {
		t.Error("an address with no port was accepted")
	}
	if err := refuseNonPublic("tcp", "example.com:80", nil); err == nil {
		t.Error("a name instead of an IP was accepted")
	}
}
