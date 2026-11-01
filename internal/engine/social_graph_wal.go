package engine

// DSN_49 C3: WAL-library assembly for the social graph. The single-file
// ExportSnapshot persistence (3s debounce, ≤3s crash window) is replaced by
// a vectra.Open library session: ModeAlways fsyncs every WAL frame (zero
// loss window, incl. power loss), Close checkpoints (tiered), recovery
// replays the WAL tail above the manifest watermark. This file holds the
// open/adopt/backup/corrupt-recovery helpers; the flush-era helpers they
// replace live in social_graph_publisher.go until P2.2 removes them.

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/projanvil/vectra"
)

// walLibraryExists reports whether any durable-library artifact sits next to
// path — the snapshot file itself, a WAL segment directory, or a checkpoint
// watermark snapshot (<base>-<lsn>.db). It answers "did a previous session
// ever persist anything here", which is the loaded flag's true question:
// vectra.Open succeeds on a fresh path too (creating a new library), so
// "Open succeeded" must never be read as "we restored data".
func walLibraryExists(path string) bool {
	if _, err := os.Stat(path); err == nil {
		return true
	}
	if _, err := os.Stat(path + ".wal"); err == nil {
		return true
	}
	matches, _ := filepath.Glob(watermarkGlob(path))
	return len(matches) > 0
}

// walLibraryIsLegacySingleFile reports whether the only artifact is the bare
// snapshot file — the single-file era: a v0.6/v3 legacy snapshot, or a v8
// snapshot written by the pre-DSN_49 ExportSnapshot path (1abb4d2 already
// ran on v0.14.4, so both byte versions are in the wild). Either way the
// first WAL-mode Open adopts it; the caller then forces a checkpoint so a
// restart reads the manifest instead of replaying an empty WAL over the
// adopted base (plan-audit B1).
func walLibraryIsLegacySingleFile(path string) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	if _, err := os.Stat(path + ".wal"); err == nil {
		return false
	}
	matches, _ := filepath.Glob(watermarkGlob(path))
	return len(matches) == 0
}

func watermarkGlob(path string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + "-*.db"
}

// backupLegacySnapshot copies the single-file snapshot to a version-neutral
// .bak next to it before the first WAL-mode Open adopts it: the engine's
// adoption branch writes no rollback artifact of its own (retainLegacyArtifact
// only fires for manifest loads) and never cleans the bare path, so without
// this copy a binary rollback would silently reopen pre-migration data and
// lose every post-migration write (spec-audit M1). Idempotent: an existing
// .bak is kept.
func backupLegacySnapshot(path string) error {
	bak := path + ".bak"
	if _, err := os.Stat(bak); err == nil {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return os.WriteFile(bak, data, 0o600)
}

// openSocialGraphWAL opens (or creates) the WAL library at path. existed
// reports whether any library artifact predated the Open — the loaded flag
// callers need, since Open on a fresh path also "succeeds" (creating an
// empty library) and must not be mistaken for a restore (plan-audit B2).
// When adopting a legacy single-file snapshot it forces one Seal so the
// adopted base is checkpointed behind a manifest — without it, the next
// Open sees WAL segments with no manifest and replays from an empty graph,
// silently dropping the adopted data (plan-audit B1).
func openSocialGraphWAL(path string, logger *slog.Logger) (g *vectra.Graph, existed bool, err error) {
	adopt := walLibraryIsLegacySingleFile(path)
	existed = adopt || walLibraryExists(path)
	if adopt {
		if bErr := backupLegacySnapshot(path); bErr != nil {
			logger.Warn("social graph legacy backup failed; proceeding with adoption", "error", bErr)
		}
	}
	g, err = vectra.Open(path, vectra.Options{
		WALMode: vectra.ModeAlways,
		OnVecSkip: func(key, index string) {
			// skip-and-warn intake (DSN_49 C2): dimension drift after an
			// embedding-model change lands here; queries then fail the dim
			// check and surface ErrVectorIndexNotReady.
			logger.Warn("social graph vector intake skipped", "agent", key, "index", index)
		},
	})
	if err != nil {
		return nil, false, err
	}
	if adopt {
		if sErr := g.Seal(); sErr != nil {
			logger.Error("social graph adoption checkpoint failed", "error", sErr)
		} else {
			logger.Info("social graph adopted single-file snapshot into WAL library", "path", path)
		}
	}
	return g, existed, nil
}

// recoverCorruptLibrary quarantines a WAL library that failed to open:
// every artifact (snapshot file, .wal directory, watermark snapshots) moves
// under a .corrupt-<ts> suffix, then a fresh library is opened in place so
// the legacy-migration path can repopulate it this session. Any failure
// returns (nil, err) — the caller degrades to an in-memory session rather
// than recycling the corrupt rename loop of the single-file era (which the
// WAL library ignores entirely: with a manifest present the engine never
// reads the bare path again).
func recoverCorruptLibrary(path string, logger *slog.Logger) (*vectra.Graph, error) {
	suffix := ".corrupt-" + time.Now().UTC().Format("20060102T150405Z")
	quarantine := func(p string) {
		if _, err := os.Stat(p); err != nil {
			return
		}
		if err := os.Rename(p, p+suffix); err != nil {
			logger.Error("social graph corrupt-artifact quarantine failed", "path", p, "error", err)
		}
	}
	quarantine(path)
	quarantine(path + ".wal") // carries manifest.json inside (wal.go manifestName)
	matches, _ := filepath.Glob(watermarkGlob(path))
	for _, m := range matches {
		quarantine(m)
	}
	g, err := vectra.Open(path, vectra.Options{WALMode: vectra.ModeAlways})
	if err != nil {
		return nil, fmt.Errorf("reopen after quarantine: %w", err)
	}
	logger.Warn("social graph library was corrupt; quarantined and rebuilt fresh", "suffix", suffix)
	return g, nil
}

// isNotExistsError classifies Open failures that must NOT trigger the
// corrupt-quarantine path (a genuinely absent library is the normal
// first-run case).
func isNotExistsError(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}
