package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// AppSettingsRepo is a thin key/value repository backed by the global DB's
// app_settings table (DSN_32 §4.5.2). It stores global, runtime-editable
// application preferences — currently the user-configured uv binary path
// under key AppSettingsKeyUvBinaryPath.
//
// All values are strings. A missing key is NOT an error: Get returns ("", nil)
// so callers can treat the empty string as "use the default resolution".
type AppSettingsRepo struct {
	db *sql.DB
}

// AppSettingsKeyUvBinaryPath is the app_settings key holding the
// user-configured absolute path to the uv binary. Empty value (or absent
// row) means "no explicit path; fall back to OS detection / Corpit-managed".
const AppSettingsKeyUvBinaryPath = "uv.binary_path"

// NewAppSettingsRepo creates an AppSettingsRepo against the given (global) DB.
func NewAppSettingsRepo(db *sql.DB) *AppSettingsRepo {
	return &AppSettingsRepo{db: db}
}

// Get returns the value for key, or ("", nil) if the key is not present.
// Missing-key is deliberately not an error — callers use the empty string to
// drive the default-resolution path (DSN_32 §4.4.1 tier-1 fallthrough).
func (r *AppSettingsRepo) Get(ctx context.Context, key string) (string, error) {
	var value string
	err := r.db.QueryRowContext(ctx,
		`SELECT value FROM app_settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("app_settings get %q: %w", key, err)
	}
	return value, nil
}

// Set upserts the value for key. An empty value is stored as-is and is
// meaningful: it clears a previously-set explicit path so ResolveUvBinary
// resumes auto-detection.
func (r *AppSettingsRepo) Set(ctx context.Context, key, value string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP`,
		key, value)
	if err != nil {
		return fmt.Errorf("app_settings set %q: %w", key, err)
	}
	return nil
}
