package agent

import (
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// WorkingMemory holds session-level memory for an agent within a specific room.
type WorkingMemory struct {
	CurrentTopicSummary string
	OpenThreads         []string
	LastSpokeAt         time.Time
	PendingReplyTo      string
	RecentSpeakers      []string // bounded to maxRecent
	maxRecent           int
}

// NewWorkingMemory creates a new WorkingMemory with default settings.
func NewWorkingMemory() *WorkingMemory {
	return &WorkingMemory{
		maxRecent: 10,
	}
}

// Update processes a new message and updates working memory state.
func (wm *WorkingMemory) Update(msg *repository.Message) {
	if msg.SenderID == "system" {
		return
	}
	wm.RecentSpeakers = append(wm.RecentSpeakers, msg.SenderID)
	if len(wm.RecentSpeakers) > wm.maxRecent {
		wm.RecentSpeakers = wm.RecentSpeakers[len(wm.RecentSpeakers)-wm.maxRecent:]
	}
}

// SetTopicSummary updates the current topic summary.
func (wm *WorkingMemory) SetTopicSummary(summary string) {
	wm.CurrentTopicSummary = summary
}

// MarkSpoke records that the agent just spoke.
func (wm *WorkingMemory) MarkSpoke() {
	wm.LastSpokeAt = time.Now()
}
