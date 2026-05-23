package engine

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ArtifactVersion represents a single version of an artifact with diff metadata.
type ArtifactVersion struct {
	ID         string    `json:"id"`
	ArtifactID string    `json:"artifact_id"`
	Version    int       `json:"version"`
	Content    string    `json:"content"`
	AuthorID   string    `json:"author_id"`
	Comment    string    `json:"comment"`
	CreatedAt  time.Time `json:"created_at"`
}

// ReviewStatus is the state of a review request.
type ReviewStatus string

const (
	ReviewPending  ReviewStatus = "pending"
	ReviewApproved ReviewStatus = "approved"
	ReviewRejected ReviewStatus = "rejected"
)

// ArtifactReview tracks a review request on an artifact version.
type ArtifactReview struct {
	ID         string       `json:"id"`
	ArtifactID string       `json:"artifact_id"`
	Version    int          `json:"version"`
	ReviewerID string       `json:"reviewer_id"`
	Status     ReviewStatus `json:"status"`
	Feedback   string       `json:"feedback"`
	CreatedAt  time.Time    `json:"created_at"`
	UpdatedAt  time.Time    `json:"updated_at"`
}

// ArtifactManager extends TaskManager with versioning and review.
type ArtifactManager struct {
	db       *sql.DB
	taskMgr  *TaskManager
	eventBus *EventBus
	logger   *slog.Logger
}

// NewArtifactManager creates an artifact manager.
func NewArtifactManager(db *sql.DB, taskMgr *TaskManager, eventBus *EventBus) *ArtifactManager {
	return &ArtifactManager{
		db:       db,
		taskMgr:  taskMgr,
		eventBus: eventBus,
		logger:   slog.With("component", "artifact_mgr"),
	}
}

// CreateVersion stores a new version of an artifact. If first version,
// creates the base artifact via TaskManager.
func (am *ArtifactManager) CreateVersion(ctx context.Context, taskID, agentID, artType, name, content, comment string) (*ArtifactVersion, error) {
	// See if an artifact with this name and task already exists.
	arts, err := am.taskMgr.ListArtifacts(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("list artifacts: %w", err)
	}

	var existing *repository.Artifact
	for _, a := range arts {
		if a.Name == name {
			existing = a
			break
		}
	}

	if existing == nil {
		// Create new base artifact.
		a, err := am.taskMgr.CreateArtifact(ctx, taskID, agentID, artType, name, content)
		if err != nil {
			return nil, fmt.Errorf("create artifact: %w", err)
		}
		existing = a
	}

	// Determine next version number.
	var maxVer int
	err = am.db.QueryRowContext(ctx,
		"SELECT COALESCE(MAX(version), 0) FROM artifact_versions WHERE artifact_id = ?",
		existing.ID).Scan(&maxVer)
	if err != nil {
		return nil, fmt.Errorf("query max version: %w", err)
	}

	ver := &ArtifactVersion{
		ID:         repository.NewID(),
		ArtifactID: existing.ID,
		Version:    maxVer + 1,
		Content:    content,
		AuthorID:   agentID,
		Comment:    comment,
		CreatedAt:  time.Now(),
	}

	_, err = am.db.ExecContext(ctx, `
		INSERT INTO artifact_versions (id, artifact_id, version, content, author_id, comment, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ver.ID, ver.ArtifactID, ver.Version, ver.Content, ver.AuthorID, ver.Comment, ver.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("insert version: %w", err)
	}

	// Update base artifact content to latest.
	_, err = am.db.ExecContext(ctx,
		"UPDATE artifacts SET content = ? WHERE id = ?", content, existing.ID)
	if err != nil {
		return nil, fmt.Errorf("update artifact content: %w", err)
	}

	am.logger.Info("artifact version created", "artifact", existing.ID, "version", ver.Version)
	return ver, nil
}

// ListVersions returns all versions of an artifact.
func (am *ArtifactManager) ListVersions(ctx context.Context, artifactID string) ([]*ArtifactVersion, error) {
	rows, err := am.db.QueryContext(ctx, `
		SELECT id, artifact_id, version, content, author_id, comment, created_at
		FROM artifact_versions WHERE artifact_id = ? ORDER BY version ASC`, artifactID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var vs []*ArtifactVersion
	for rows.Next() {
		v := &ArtifactVersion{}
		if err := rows.Scan(&v.ID, &v.ArtifactID, &v.Version, &v.Content, &v.AuthorID, &v.Comment, &v.CreatedAt); err != nil {
			return nil, err
		}
		vs = append(vs, v)
	}
	return vs, rows.Err()
}

// Diff returns a simple line-based diff between two versions.
func (am *ArtifactManager) Diff(ctx context.Context, artifactID string, v1, v2 int) (string, error) {
	ver1, err := am.getVersion(ctx, artifactID, v1)
	if err != nil {
		return "", fmt.Errorf("get version %d: %w", v1, err)
	}
	ver2, err := am.getVersion(ctx, artifactID, v2)
	if err != nil {
		return "", fmt.Errorf("get version %d: %w", v2, err)
	}
	return simpleDiff(ver1.Content, ver2.Content), nil
}

func (am *ArtifactManager) getVersion(ctx context.Context, artifactID string, version int) (*ArtifactVersion, error) {
	v := &ArtifactVersion{}
	err := am.db.QueryRowContext(ctx, `
		SELECT id, artifact_id, version, content, author_id, comment, created_at
		FROM artifact_versions WHERE artifact_id = ? AND version = ?`,
		artifactID, version).Scan(&v.ID, &v.ArtifactID, &v.Version, &v.Content, &v.AuthorID, &v.Comment, &v.CreatedAt)
	if err != nil {
		return nil, err
	}
	return v, nil
}

// RequestReview creates a review request for an artifact.
func (am *ArtifactManager) RequestReview(ctx context.Context, artifactID string, version int, reviewerID string) (*ArtifactReview, error) {
	rev := &ArtifactReview{
		ID:         repository.NewID(),
		ArtifactID: artifactID,
		Version:    version,
		ReviewerID: reviewerID,
		Status:     ReviewPending,
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}

	_, err := am.db.ExecContext(ctx, `
		INSERT INTO artifact_reviews (id, artifact_id, version, reviewer_id, status, feedback, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, '', ?, ?)`,
		rev.ID, rev.ArtifactID, rev.Version, rev.ReviewerID, rev.Status, rev.CreatedAt, rev.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("insert review: %w", err)
	}

	am.logger.Info("review requested", "artifact", artifactID, "reviewer", reviewerID)
	return rev, nil
}

// SubmitReview submits a review decision.
func (am *ArtifactManager) SubmitReview(ctx context.Context, reviewID string, status ReviewStatus, feedback string) error {
	result, err := am.db.ExecContext(ctx, `
		UPDATE artifact_reviews SET status = ?, feedback = ?, updated_at = ? WHERE id = ?`,
		status, feedback, time.Now(), reviewID)
	if err != nil {
		return fmt.Errorf("update review: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return fmt.Errorf("review not found: %s", reviewID)
	}
	am.logger.Info("review submitted", "review", reviewID, "status", status)
	return nil
}

// ListReviews returns all reviews for an artifact.
func (am *ArtifactManager) ListReviews(ctx context.Context, artifactID string) ([]*ArtifactReview, error) {
	rows, err := am.db.QueryContext(ctx, `
		SELECT id, artifact_id, version, reviewer_id, status, feedback, created_at, updated_at
		FROM artifact_reviews WHERE artifact_id = ? ORDER BY created_at ASC`, artifactID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var revs []*ArtifactReview
	for rows.Next() {
		r := &ArtifactReview{}
		if err := rows.Scan(&r.ID, &r.ArtifactID, &r.Version, &r.ReviewerID, &r.Status, &r.Feedback, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		revs = append(revs, r)
	}
	return revs, rows.Err()
}

// simpleDiff produces a minimal unified-style diff showing added/removed lines.
func simpleDiff(old, new string) string {
	oldLines := strings.Split(old, "\n")
	newLines := strings.Split(new, "\n")

	var sb strings.Builder
	maxLen := len(oldLines)
	if len(newLines) > maxLen {
		maxLen = len(newLines)
	}

	for i := 0; i < maxLen; i++ {
		var o, n string
		if i < len(oldLines) {
			o = oldLines[i]
		}
		if i < len(newLines) {
			n = newLines[i]
		}
		if o != n {
			if o != "" {
				sb.WriteString(fmt.Sprintf("- %s\n", o))
			}
			if n != "" {
				sb.WriteString(fmt.Sprintf("+ %s\n", n))
			}
		}
	}
	return sb.String()
}
