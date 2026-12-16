package remote

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

type legacyConfigFixture struct {
	core.Core
	check, start int
}

func (c *legacyConfigFixture) Check(config []byte) error {
	if string(config) != "existing wire" {
		return fmt.Errorf("unexpected config")
	}
	c.check++
	return nil
}
func (c *legacyConfigFixture) Start(config []byte) error {
	if string(config) != "existing wire" {
		return fmt.Errorf("unexpected config")
	}
	c.start++
	return nil
}

type configRequestKey struct{}
type contextualConfigFixture struct {
	legacyConfigFixture
	seen []string
}

func (c *contextualConfigFixture) CheckContext(ctx context.Context, config []byte) error {
	if string(config) != "existing wire" {
		return fmt.Errorf("config changed")
	}
	c.seen = append(c.seen, "check:"+ctx.Value(configRequestKey{}).(string))
	return ctx.Err()
}
func (c *contextualConfigFixture) StartContext(ctx context.Context, config []byte) error {
	if string(config) != "existing wire" {
		return fmt.Errorf("config changed")
	}
	c.seen = append(c.seen, "start:"+ctx.Value(configRequestKey{}).(string))
	return ctx.Err()
}
func TestConfigDispatchPreservesWireAndPlainCoreFallback(t *testing.T) {
	c := &legacyConfigFixture{}
	for _, path := range []string{"/check", "/start"} {
		request := httptest.NewRequest("POST", path, strings.NewReader(fmt.Sprintf(`{"Config":%q}`, base64.StdEncoding.EncodeToString([]byte("existing wire")))))
		response := httptest.NewRecorder()
		Handler(c).ServeHTTP(response, request)
		if response.Code != 200 || response.Body.String() != "{}\n" {
			t.Fatalf("legacy wire changed: status=%d", response.Code)
		}
	}
	if c.check != 1 || c.start != 1 {
		t.Fatal("ordinary Core fallback not used")
	}
}
func TestConfigDispatchUsesRequestContextForBothOperations(t *testing.T) {
	c := &contextualConfigFixture{}
	for _, path := range []string{"/check", "/start"} {
		request := httptest.NewRequest("POST", path, strings.NewReader(fmt.Sprintf(`{"Config":%q}`, base64.StdEncoding.EncodeToString([]byte("existing wire")))))
		request = request.WithContext(context.WithValue(request.Context(), configRequestKey{}, "bound to request"))
		response := httptest.NewRecorder()
		Handler(c).ServeHTTP(response, request)
		if response.Code != 200 {
			t.Fatalf("contextual dispatch failed: status=%d", response.Code)
		}
	}
	if c.check != 0 || c.start != 0 || strings.Join(c.seen, ",") != "check:bound to request,start:bound to request" {
		t.Fatal("request context bypassed or mixed")
	}
}
