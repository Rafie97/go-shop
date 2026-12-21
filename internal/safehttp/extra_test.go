package safehttp

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestLookupAndDialErrors(t *testing.T) {
	old := lookupIPAddr
	t.Cleanup(func() { lookupIPAddr = old })
	lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	addrs, err := defaultLookup(context.Background(), "example.test")
	if err != nil || len(addrs) != 1 || addrs[0].String() != "93.184.216.34" {
		t.Fatalf("defaultLookup = %v, %v", addrs, err)
	}
	lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	// A refused connection reports the dial error.
	c := ForTests()
	if _, err := c.Get(context.Background(), "http://127.0.0.1:1/"); err == nil {
		t.Fatal("unreachable port succeeded")
	}
	lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return nil, errors.New("dns failed")
	}
	if _, err := defaultLookup(context.Background(), "down.test"); err == nil {
		t.Fatal("lookup failure returned nil error")
	}
}

func TestDefaultsStatusErrorsAndLiteralLookup(t *testing.T) {
	c := newClient(options{})
	if c.timeout != Timeout || c.maxBytes != MaxResponseBytes || c.allowHTTP {
		t.Fatalf("default client = %v %v %v", c.timeout, c.maxBytes, c.allowHTTP)
	}
	var err error = &StatusError{Code: 404}
	if err.Error() != "outside URL returned HTTP 404" {
		t.Fatalf("StatusError message = %q", err.Error())
	}
	var converted *StatusError
	if !errors.As(err, &converted) || converted.Code != 404 {
		t.Fatal("StatusError type check failed")
	}
	addrs, err := defaultLookup(context.Background(), "93.184.216.34")
	if err != nil || len(addrs) != 1 || addrs[0].String() != "93.184.216.34" {
		t.Fatalf("literal lookup = %v, %v", addrs, err)
	}
	// Two code paths in GetWithHeader: an oversized body is refused.
}
