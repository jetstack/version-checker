package acr

import (
	"context"
	"testing"
	"time"
)

func TestGetACRClientReturnsCachedClientWhileTokenIsValid(t *testing.T) {
	c, err := New(Options{})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	cached := &acrClient{tokenExpiry: time.Now().Add(time.Hour)}
	c.cachedACRClient["registry.example.azurecr.io"] = cached

	got, err := c.getACRClient(context.Background(), "registry.example.azurecr.io")
	if err != nil {
		t.Fatalf("getACRClient() error = %v", err)
	}
	if got != cached {
		t.Fatal("getACRClient() did not reuse the cached client while its token was still valid")
	}
}

func TestGetACRClientDoesNotReturnCachedClientAfterExpiry(t *testing.T) {
	c, err := New(Options{})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	expired := &acrClient{tokenExpiry: time.Now().Add(-time.Hour)}
	c.cachedACRClient["registry.example.azurecr.io"] = expired

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	got, err := c.getACRClient(ctx, "registry.example.azurecr.io")
	if err == nil {
		t.Fatal("getACRClient() returned no error for an expired token with a cancelled context")
	}
	if got == expired {
		t.Fatal("getACRClient() returned the expired cached client")
	}
}
