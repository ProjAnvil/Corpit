package engine

import "github.com/ProjAnvil/Corpit/internal/storage/repository"

// DecisionRecordRepo returns the repository backing agent decision records.
func (e *Engine) DecisionRecordRepo() *repository.DecisionRecordRepo {
	return e.decisionRecordRepo
}

// MessageRepo returns the repository backing chat messages.
func (e *Engine) MessageRepo() *repository.MessageRepo {
	return e.messageRepo
}
