package registry

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestAServerThatDoesNotAnswerIsNotAskedAgainStraightAway(t *testing.T) {
	dials := map[string]int{}
	dialer := &pausingDialer{failures: map[string]time.Time{}, dial: func(_ context.Context, _, address string) (net.Conn, error) {
		dials[address]++
		if address == "down:443" {
			return nil, errors.New("timeout")
		}
		return nil, nil
	}}
	for range 3 {
		if _, err := dialer.DialContext(context.Background(), "tcp", "down:443"); err == nil {
			t.Fatal("expected an error")
		}
		if _, err := dialer.DialContext(context.Background(), "tcp", "up:443"); err != nil {
			t.Fatal(err)
		}
	}
	if dials["down:443"] != 1 || dials["up:443"] != 3 {
		t.Fatalf("dials = %v", dials)
	}

	dialer.failures["down:443"] = time.Now().Add(-dialPause)
	dialer.DialContext(context.Background(), "tcp", "down:443")
	if dials["down:443"] != 2 {
		t.Fatal("never asked again")
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	delete(dialer.failures, "down:443")
	dialer.DialContext(cancelled, "tcp", "down:443")
	if len(dialer.failures) != 0 {
		t.Fatal("a cancelled scan counted against the server")
	}
}
