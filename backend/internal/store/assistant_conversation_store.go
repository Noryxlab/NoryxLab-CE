package store

import "github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/assistant"

// AssistantConversationStore keeps the threads of the project surface.
//
// Scoped by project and by person on every read, rather than filtered after
// the fact: a conversation holds what it read, so handing one to the wrong
// reader hands them what that person could see.
type AssistantConversationStore interface {
	ListByProject(userID, projectID string, limit int) ([]assistant.Conversation, error)
	GetByID(id string) (assistant.Conversation, bool, error)
	Upsert(item assistant.Conversation) error
	AppendMessage(message assistant.Message) error
	ListMessages(conversationID string, limit int) ([]assistant.Message, error)
	Delete(id string) error
	// DeleteByProject is what makes keeping them defensible: a conversation
	// is a project asset and goes when the project goes.
	DeleteByProject(projectID string) error
}
