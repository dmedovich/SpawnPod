package main

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

func TestSelectReachableControl(t *testing.T) {
	lookup := func(_ context.Context, network, host string) ([]netip.Addr, error) {
		if network != "ip4" {
			t.Fatalf("unexpected lookup network %q", network)
		}
		if host == "data.forgejo.org" {
			return []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("1.1.1.1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("::ffff:8.8.8.8")}, nil
	}
	var probes int
	check := func(_ context.Context, name string, addr netip.Addr) error {
		probes++
		if name == "data.forgejo.org" && addr.String() == "1.1.1.1" {
			return context.DeadlineExceeded
		}
		if name != "codeberg.org" || addr.String() != "8.8.8.8" {
			t.Fatalf("unexpected probe %s %s", name, addr)
		}
		return nil
	}
	host, ip, err := selectUpstream(t.Context(), "", "", lookup, check)
	if err != nil || probes != 2 || host != "codeberg.org" || ip.String() != "8.8.8.8" {
		t.Fatalf("selected %s %s after %d probes: %v", host, ip, probes, err)
	}
	unavailable := func(context.Context, string, netip.Addr) error { return context.DeadlineExceeded }
	if _, _, err := selectUpstream(t.Context(), "", "", lookup, unavailable); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected failure when every public control timed out, got %v", err)
	}
}

func TestExplicitPinNeverFallsBack(t *testing.T) {
	lookup := func(context.Context, string, string) ([]netip.Addr, error) {
		t.Fatal("explicit configuration must not trigger DNS or discovery")
		return nil, nil
	}
	var probes int
	check := func(_ context.Context, host string, addr netip.Addr) error {
		probes++
		if host != "git.example.org" || addr.String() != "1.1.1.1" {
			t.Fatalf("unexpected probe %s %s", host, addr)
		}
		return context.DeadlineExceeded
	}
	for _, pin := range [][2]string{
		{"git.example.org", ""}, {"", "1.1.1.1"}, {"git.example.org", "127.0.0.1"},
		{"git.example.org", "192.0.2.1"}, {"git.example.org", "::ffff:1.1.1.1"},
	} {
		if _, _, err := selectUpstream(t.Context(), pin[0], pin[1], lookup, check); err == nil {
			t.Fatalf("accepted invalid pin %v", pin)
		}
	}
	_, _, err := selectUpstream(t.Context(), "git.example.org", "1.1.1.1", lookup, check)
	if probes != 1 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected only the explicit pin to be probed, got %d probes and %v", probes, err)
	}
}
