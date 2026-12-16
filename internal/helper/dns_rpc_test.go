package helper

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/remote"
)

type queryCore struct {
	fakeCore
	query func(context.Context, string, string) (*core.DNSResponse, error)
}

func (c *queryCore) QueryDNS(ctx context.Context, name, qtype string) (*core.DNSResponse, error) {
	return c.query(ctx, name, qtype)
}

func TestFilteredDNSRPCUsesWrappedResolver(t *testing.T) {
	queried := make(chan [2]string, 1)
	c := &queryCore{query: func(ctx context.Context, name, qtype string) (*core.DNSResponse, error) {
		queried <- [2]string{name, qtype}
		return &core.DNSResponse{Rcode: "NOERROR", Answers: []core.DNSRecord{
			{Name: name + ".", Type: qtype, TTL: 30, Data: "fd7a:115c:a1e0::2"},
		}}, nil
	}}
	server := httptest.NewServer(remote.Handler(&filtered{Core: c}))
	defer server.Close()
	response, err := http.Post(server.URL+"/dns", "application/json",
		strings.NewReader(`{"Name":"peer.example.test","Type":"AAAA"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var answer core.DNSResponse
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || answer.Rcode != "NOERROR" ||
		len(answer.Answers) != 1 || answer.Answers[0].Data != "fd7a:115c:a1e0::2" {
		t.Fatalf("wrapped resolver answer lost: HTTP %d, %+v", response.StatusCode, answer)
	}
	if got := <-queried; got != [2]string{"peer.example.test", "AAAA"} {
		t.Fatalf("query changed: %v", got)
	}
}

func TestFilteredDNSRPCPropagatesCancellation(t *testing.T) {
	entered, cancelled := make(chan struct{}), make(chan struct{})
	c := &queryCore{query: func(ctx context.Context, _, _ string) (*core.DNSResponse, error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		return nil, ctx.Err()
	}}
	server := httptest.NewServer(remote.Handler(&filtered{Core: c}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/dns",
		strings.NewReader(`{"Name":"peer.example.test","Type":"A"}`))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		response, err := http.DefaultClient.Do(request)
		if response != nil {
			response.Body.Close()
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("resolver was not called")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation lost: %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("wrapped resolver did not receive cancellation")
	}
}

func TestFilteredDNSRPCDoesNotReplaceMissingResolver(t *testing.T) {
	server := httptest.NewServer(remote.Handler(&filtered{Core: &fakeCore{}}))
	defer server.Close()
	response, err := http.Post(server.URL+"/dns", "application/json",
		strings.NewReader(`{"Name":"peer.example.test","Type":"A"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("missing core resolver was replaced: HTTP %d", response.StatusCode)
	}
}
