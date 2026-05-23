package engine

import "github.com/ProjAnvil/Corpit/internal/storage/repository"

// SocialEdgeRepo returns the repository backing the social relationship graph.
func (e *Engine) SocialEdgeRepo() *repository.SocialEdgeRepo {
	return e.socialEdgeRepo
}

// DecisionRecordRepo returns the repository backing agent decision records.
func (e *Engine) DecisionRecordRepo() *repository.DecisionRecordRepo {
	return e.decisionRecordRepo
}

// MessageRepo returns the repository backing chat messages.
func (e *Engine) MessageRepo() *repository.MessageRepo {
	return e.messageRepo
}
