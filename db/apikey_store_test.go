package db

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAPIKeyStoreLifecycle(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "apikeys.db")
	if err := InitAPIKeyStoreWithPath(dbPath); err != nil {
		t.Fatalf("InitAPIKeyStoreWithPath failed: %v", err)
	}

	if HasActiveAPIKeys() {
		t.Fatal("expected no active API keys initially")
	}

	created, err := CreateAPIKey("Cursor IDE")
	if err != nil {
		t.Fatalf("CreateAPIKey failed: %v", err)
	}
	if !strings.HasPrefix(created.RawKey, "ve_mcp_") {
		t.Fatalf("unexpected raw key format: %s", created.RawKey)
	}
	if !HasActiveAPIKeys() {
		t.Fatal("expected active API keys after creation")
	}
	if !ValidateAPIKey(created.RawKey) {
		t.Fatal("expected created API key to validate")
	}
	if ValidateAPIKey("ve_mcp_invalid_token") {
		t.Fatal("expected invalid API key to be rejected")
	}

	keys, err := ListAPIKeys()
	if err != nil {
		t.Fatalf("ListAPIKeys failed: %v", err)
	}
	if len(keys) != 1 || keys[0].Name != "Cursor IDE" || !keys[0].Active || keys[0].LastUsedAt == "" {
		t.Fatalf("unexpected listed keys: %+v", keys)
	}

	if err := RevokeAPIKey(created.ID); err != nil {
		t.Fatalf("RevokeAPIKey failed: %v", err)
	}
	if ValidateAPIKey(created.RawKey) {
		t.Fatal("expected revoked API key to fail validation")
	}
	if HasActiveAPIKeys() {
		t.Fatal("expected no active API keys after revocation")
	}
}
