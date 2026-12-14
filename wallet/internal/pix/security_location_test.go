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

func TestExploitC1_LoopbackAndPrivateHostsAreAccepted(t *testing.T) {
	c := NewLocationClient("http")
	for _, location := range []string{
		"127.0.0.1:5434/x",
		"localhost:9090/x",
		"[::1]:3000/x",
		"[::ffff:127.0.0.1]:80/x",
		"169.254.169.254/x",
		"10.0.0.1/x",
		"192.168.0.1/x",
		"2130706433/x",
		"0x7f.1/x",
		"0x7f000001/x",
		"017700000001/x",
		"127.1/x",
		"127.0.0.1.nip.io/x",
		"metadata.google.internal/x",
	} {
		t.Run(location, func(t *testing.T) {
			if _, err := c.locationURL(location); err != nil {
				t.Fatalf("locationURL(%q) = %v; the finding is that it is accepted", location, err)
			}
		})
	}
}

func TestExploitC1_TheWalletRequestsALoopbackLocation(t *testing.T) {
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
