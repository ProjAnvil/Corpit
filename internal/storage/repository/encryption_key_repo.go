package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// EncryptionKey represents a row in the encryption_keys table.
type EncryptionKey struct {
	ID         string
	PublicKey  string
	PrivateKey string
	CreatedAt  time.Time
}

// EncryptionKeyRepo provides access to encryption_keys.
type EncryptionKeyRepo struct {
	db *sql.DB
}

func NewEncryptionKeyRepo(db *sql.DB) *EncryptionKeyRepo {
	return &EncryptionKeyRepo{db: db}
}

// Create inserts a new encryption key pair.
func (r *EncryptionKeyRepo) Create(ctx context.Context, ek *EncryptionKey) error {
	if ek.ID == "" {
		ek.ID = NewID()
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO encryption_keys (id, public_key, private_key) VALUES (?, ?, ?)`,
		ek.ID, ek.PublicKey, ek.PrivateKey)
	if err != nil {
		return fmt.Errorf("insert encryption key: %w", err)
	}
	return nil
}

// Get returns the first (and typically only) encryption key pair.
func (r *EncryptionKeyRepo) Get(ctx context.Context) (*EncryptionKey, error) {
	ek := &EncryptionKey{}
	err := r.db.QueryRowContext(ctx,
		`SELECT id, public_key, private_key, created_at FROM encryption_keys ORDER BY created_at LIMIT 1`).
		Scan(&ek.ID, &ek.PublicKey, &ek.PrivateKey, &ek.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("get encryption key: %w", err)
	}
	return ek, nil
}

// DeleteAll removes all encryption key rows. Used when rotating the key pair
// in the (safe) case where no provider configs depend on it.
func (r *EncryptionKeyRepo) DeleteAll(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM encryption_keys`)
	if err != nil {
		return fmt.Errorf("delete encryption keys: %w", err)
	}
	return nil
}
