package singbox

import (
	"context"
	"net"
	"testing"
)

// A dial ends with its request and with the box; a connection made is left
// alone when they end.
func TestTiedDialEndsWithTheRequestOrTheBox(t *testing.T) {
	block := func(ctx context.Context) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	for _, name := range []string{"request", "box"} {
		request, endRequest := context.WithCancel(context.Background())
		box, endBox := context.WithCancel(context.Background())
		if name == "request" {
			endRequest()
		} else {
			endBox()
		}
		if _, err := tiedDial(request, box, block); err == nil {
			t.Fatalf("%s over: the dial went on", name)
		}
		endRequest()
		endBox()
	}
	request, endRequest := context.WithCancel(context.Background())
	box, endBox := context.WithCancel(context.Background())
	var dialed context.Context
	if _, err := tiedDial(request, box, func(ctx context.Context) (net.Conn, error) {
		dialed = ctx
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	endRequest()
	endBox()
	if dialed.Err() != nil {
		t.Fatal("ending the request and the box canceled a dial that had succeeded")
	}
}
