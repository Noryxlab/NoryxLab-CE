// Package assistant holds what a conversation is, once it stops being a
// browser's memory.
//
// Transcripts lived in the assistant service's process and were deliberately
// not persisted: a transcript on a health-data platform should not quietly
// acquire a disk of its own, and losing context on a restart is cheaper than
// a transcript nobody knows how to delete.
//
// ADR-062 decided otherwise, and supplied what the first decision was
// missing: a conversation is held in one project, sees that project and
// nothing else, and is therefore **a project asset** - deleted with the
// project, visible by project role, audited. A surface people work in every
// day cannot lose their threads on a pod restart.
//
// What makes keeping them defensible is not the storage but the half that
// was missing: deletion. A conversation holds what it read - a project's code
// today, its regulated data tomorrow - so the person who held it can delete
// it, and it goes when the project goes.
package assistant

import "time"

// Conversation is one thread, in one project.
type Conversation struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectId"`
	UserID    string `json:"-"`
	// Title is the opening question, trimmed. Written once and not by a
	// model: a thread somebody looks for a week later is found by what they
	// asked, and a generated title is one more thing that can be wrong.
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Turns says which thread was a question and which was an afternoon.
	Turns int `json:"turns"`
}

// Message is one turn, kept in order.
type Message struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversationId"`
	Role           string    `json:"role"`
	Content        string    `json:"content"`
	CreatedAt      time.Time `json:"createdAt"`
}
