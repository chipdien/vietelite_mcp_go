package db

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const apiKeyPrefix = "ve_mcp_"

var (
	apiKeyDB   *sql.DB
	apiKeyMu   sync.RWMutex
	apiKeyPath = filepath.Join("data", "apikeys.db")
)

// APIKeyInfo describes a stored MCP API key without its secret hash.
type APIKeyInfo struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	KeyPrefix  string `json:"key_prefix"`
	CreatedAt  string `json:"created_at"`
	LastUsedAt string `json:"last_used_at,omitempty"`
	RevokedAt  string `json:"revoked_at,omitempty"`
	Active     bool   `json:"active"`
}

// APIKeyCreated is returned once when a new API key is generated.
type APIKeyCreated struct {
	APIKeyInfo
	RawKey string `json:"raw_key"`
}

// InitAPIKeyStore initializes the default SQLite database for MCP API keys.
func InitAPIKeyStore() error {
	return InitAPIKeyStoreWithPath(filepath.Join("data", "apikeys.db"))
}

// InitAPIKeyStoreWithPath initializes the API key SQLite store at dbPath.
func InitAPIKeyStoreWithPath(dbPath string) error {
	apiKeyMu.Lock()
	defer apiKeyMu.Unlock()

	if apiKeyDB != nil && apiKeyPath == dbPath {
		return nil
	}

	dir := filepath.Dir(dbPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("failed to create api key directory: %w", err)
		}
	}

	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return fmt.Errorf("failed to open %s: %w", dbPath, err)
	}

	schema := `
CREATE TABLE IF NOT EXISTS api_keys (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  key_prefix TEXT NOT NULL,
  key_hash TEXT NOT NULL UNIQUE,
  created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
  last_used_at DATETIME,
  revoked_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_api_keys_hash ON api_keys(key_hash);
`
	if _, err := conn.Exec(schema); err != nil {
		_ = conn.Close()
		return fmt.Errorf("failed to create api_keys schema: %w", err)
	}

	if apiKeyDB != nil {
		_ = apiKeyDB.Close()
	}
	apiKeyDB = conn
	apiKeyPath = dbPath
	return nil
}

func getAPIKeyDB() (*sql.DB, error) {
	apiKeyMu.RLock()
	conn := apiKeyDB
	apiKeyMu.RUnlock()
	if conn != nil {
		return conn, nil
	}
	if err := InitAPIKeyStore(); err != nil {
		return nil, err
	}
	apiKeyMu.RLock()
	defer apiKeyMu.RUnlock()
	return apiKeyDB, nil
}

func hashAPIKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// CreateAPIKey generates a new random API key, stores its SHA-256 hash, and returns the raw key once.
func CreateAPIKey(name string) (*APIKeyCreated, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("api key name is required")
	}
	if len(name) > 100 {
		name = name[:100]
	}

	conn, err := getAPIKeyDB()
	if err != nil {
		return nil, err
	}

	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("failed to generate random key: %w", err)
	}
	rawKey := apiKeyPrefix + hex.EncodeToString(buf)
	prefix := rawKey[:15] + "..."
	keyHash := hashAPIKey(rawKey)

	res, err := conn.Exec(
		`INSERT INTO api_keys (name, key_prefix, key_hash) VALUES (?, ?, ?)`,
		name, prefix, keyHash,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to save api key: %w", err)
	}

	id, _ := res.LastInsertId()
	return &APIKeyCreated{
		APIKeyInfo: APIKeyInfo{
			ID:        id,
			Name:      name,
			KeyPrefix: prefix,
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
			Active:    true,
		},
		RawKey: rawKey,
	}, nil
}

// ListAPIKeys returns all stored API keys (active and revoked) without secret hashes.
func ListAPIKeys() ([]APIKeyInfo, error) {
	conn, err := getAPIKeyDB()
	if err != nil {
		return nil, err
	}

	rows, err := conn.Query(`
		SELECT id, name, key_prefix, created_at, last_used_at, revoked_at
		FROM api_keys
		ORDER BY id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	keys := make([]APIKeyInfo, 0)
	for rows.Next() {
		var item APIKeyInfo
		var createdAt time.Time
		var lastUsedAt, revokedAt sql.NullTime
		if err := rows.Scan(&item.ID, &item.Name, &item.KeyPrefix, &createdAt, &lastUsedAt, &revokedAt); err != nil {
			return nil, err
		}
		item.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		if lastUsedAt.Valid {
			item.LastUsedAt = lastUsedAt.Time.UTC().Format(time.RFC3339)
		}
		if revokedAt.Valid {
			item.RevokedAt = revokedAt.Time.UTC().Format(time.RFC3339)
			item.Active = false
		} else {
			item.Active = true
		}
		keys = append(keys, item)
	}
	return keys, rows.Err()
}

// RevokeAPIKey marks an API key as revoked so it can no longer authenticate.
func RevokeAPIKey(id int64) error {
	conn, err := getAPIKeyDB()
	if err != nil {
		return err
	}
	res, err := conn.Exec(
		`UPDATE api_keys SET revoked_at = CURRENT_TIMESTAMP WHERE id = ? AND revoked_at IS NULL`,
		id,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("api key not found or already revoked")
	}
	return nil
}

// HasActiveAPIKeys reports whether at least one non-revoked API key exists.
func HasActiveAPIKeys() bool {
	conn, err := getAPIKeyDB()
	if err != nil {
		return false
	}
	var count int
	if err := conn.QueryRow(`SELECT COUNT(1) FROM api_keys WHERE revoked_at IS NULL`).Scan(&count); err != nil {
		return false
	}
	return count > 0
}

// ValidateAPIKey checks whether rawToken matches an active API key and updates last_used_at.
func ValidateAPIKey(rawToken string) bool {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return false
	}
	conn, err := getAPIKeyDB()
	if err != nil {
		return false
	}
	keyHash := hashAPIKey(rawToken)
	var id int64
	err = conn.QueryRow(
		`SELECT id FROM api_keys WHERE key_hash = ? AND revoked_at IS NULL LIMIT 1`,
		keyHash,
	).Scan(&id)
	if err != nil {
		return false
	}
	_, _ = conn.Exec(`UPDATE api_keys SET last_used_at = CURRENT_TIMESTAMP WHERE id = ?`, id)
	return true
}
