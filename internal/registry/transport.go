package registry

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	dialTimeout = 5 * time.Second
	dialPause   = 30 * time.Second
)

// newTransport stops one unreachable server, such as a company registry without
// its VPN, from holding up a scan once for every package it hosts.
func newTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &pausingDialer{dial: (&net.Dialer{Timeout: dialTimeout}).DialContext, failures: map[string]time.Time{}}
	transport.DialContext = dialer.DialContext
	return transport
}

// pausingDialer fails straight away for a while after a server didn't answer.
type pausingDialer struct {
	dial     func(ctx context.Context, network, address string) (net.Conn, error)
	mu       sync.Mutex
	failures map[string]time.Time
}

func (d *pausingDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d.mu.Lock()
	failed, ok := d.failures[address]
	d.mu.Unlock()
	if ok && time.Since(failed) < dialPause {
		return nil, fmt.Errorf("%s did not answer", address)
	}
	conn, err := d.dial(ctx, network, address)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err == nil {
		delete(d.failures, address)
	} else if ctx.Err() == nil {
		d.failures[address] = time.Now()
	}
	return conn, err
}
