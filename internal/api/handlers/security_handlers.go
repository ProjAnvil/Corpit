package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"

	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// encryptionStatusDTO reports whether the encryption key pair is available and
// whether any provider configs currently rely on it (which would block key
// rotation).
type encryptionStatusDTO struct {
	Initialized      bool `json:"initialized"`
	HasEncryptedData bool `json:"has_encrypted_data"`
	EncryptedCount   int  `json:"encrypted_count"`
}

// GetEncryptionStatus returns whether the encryption key pair has been
// generated and whether any provider configs store encrypted API keys.
//
// GET /api/v1/security/encryption-status
func (h *Handler) GetEncryptionStatus(c fiber.Ctx) error {
	ctx := c.Context()

	initialized := true
	if _, err := h.eng.EncryptionKeyRepo.Get(ctx); err != nil {
		// sql.ErrNoRows (wrapped by the repo via %w) means no key yet — that is
		// the normal "uninitialized" state, not an internal error.
		if !errors.Is(err, sql.ErrNoRows) {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": fiber.Map{"message": err.Error()},
			})
		}
		initialized = false
	}

	count, err := h.countEncryptedProviderKeys(ctx)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": err.Error()},
		})
	}

	return c.JSON(encryptionStatusDTO{
		Initialized:      initialized,
		HasEncryptedData: count > 0,
		EncryptedCount:   count,
	})
}

// GenerateEncryptionKey creates (or, when safe, rotates) the encryption key
// pair used to protect provider API keys.
//
// POST /api/v1/security/encryption-key
//
// Response codes:
//   - 201: key created (or safely rotated)
//   - 409: rotation blocked because encrypted provider data exists
//   - 500: internal failure
func (h *Handler) GenerateEncryptionKey(c fiber.Ctx) error {
	ctx := c.Context()

	_, getErr := h.eng.EncryptionKeyRepo.Get(ctx)
	alreadyInitialized := getErr == nil
	if getErr != nil && !errors.Is(getErr, sql.ErrNoRows) {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": getErr.Error()},
		})
	}

	if alreadyInitialized {
		count, err := h.countEncryptedProviderKeys(ctx)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": fiber.Map{"message": err.Error()},
			})
		}
		if count > 0 {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"error": fiber.Map{
					"message": "已有 " + strconv.Itoa(count) +
						" 条加密的 provider 密钥，重新生成会让它们全部失效。如确需轮换，请先删除相关 provider 配置。",
				},
			})
		}
		// Safe to rotate: no provider depends on the existing key. Drop the old
		// row(s) so the new INSERT does not collide on the single-row convention.
		if err := h.eng.EncryptionKeyRepo.DeleteAll(ctx); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": fiber.Map{"message": "failed to clear old encryption key"},
			})
		}
	}

	kp, err := crypto.GenerateKeyPair()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": "failed to generate encryption key pair"},
		})
	}

	if err := h.eng.EncryptionKeyRepo.Create(ctx, &repository.EncryptionKey{
		PublicKey:  kp.PublicKeyPEM,
		PrivateKey: kp.PrivateKeyPEM,
	}); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": fiber.Map{"message": "failed to persist encryption key"},
		})
	}

	slog.Info("encryption key generated via security settings",
		"rotated", alreadyInitialized)

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"created":     true,
		"initialized": true,
	})
}

// countEncryptedProviderKeys returns how many provider configs reference an
// encrypted API key. It reuses the existing ProviderRegistry.ListConfigs so
// no new repo plumbing is required; provider counts are always small.
func (h *Handler) countEncryptedProviderKeys(ctx context.Context) (int, error) {
	configs, err := h.eng.ProviderRegistry.ListConfigs(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, pc := range configs {
		var m map[string]string
		if pc.Config != "" && json.Unmarshal([]byte(pc.Config), &m) == nil {
			if _, ok := m["api_key_encrypted"]; ok {
				count++
			}
		}
	}
	return count, nil
}
