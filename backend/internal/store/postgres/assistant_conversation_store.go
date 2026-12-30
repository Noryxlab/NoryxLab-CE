package postgres

import (
	"database/sql"
	"strings"
	"time"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/assistant"
)

// The threads of the project surface, kept rather than held in a process.
//
// Scoped on the way out and not filtered afterwards: a conversation holds
// what it read, so a query that returned somebody else's and trimmed it later
// would be one refactor away from handing it over.

const assistantConversationColumns = `id, project_id, user_id, title, created_at, updated_at, turns`

func (s *Store) ListAssistantConversations(userID, projectID string, limit int) ([]assistant.Conversation, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(
		`SELECT `+assistantConversationColumns+`
		 FROM assistant_conversations
		 WHERE user_id=$1 AND project_id=$2
		 ORDER BY updated_at DESC
		 LIMIT $3`,
		strings.TrimSpace(userID), strings.TrimSpace(projectID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []assistant.Conversation{}
	for rows.Next() {
		item, err := scanAssistantConversation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetAssistantConversation(id string) (assistant.Conversation, bool, error) {
	row := s.db.QueryRow(
		`SELECT `+assistantConversationColumns+` FROM assistant_conversations WHERE id=$1`,
		strings.TrimSpace(id))
	item, err := scanAssistantConversation(row)
	if err == sql.ErrNoRows {
		return assistant.Conversation{}, false, nil
	}
	if err != nil {
		return assistant.Conversation{}, false, err
	}
	return item, true, nil
}

// Upsert creates a thread or moves its clock.
//
// The title is written once, on creation: a thread is found a week later by
// what was asked, and rewriting it on every turn would make the list shift
// under somebody reading it.
func (s *Store) UpsertAssistantConversation(item assistant.Conversation) error {
	now := time.Now().UTC()
	if item.CreatedAt.IsZero() {
		item.CreatedAt = now
	}
	_, err := s.db.Exec(
		`INSERT INTO assistant_conversations (`+assistantConversationColumns+`)
		 VALUES ($1,$2,$3,$4,$5,$6,$7)
		 ON CONFLICT (id) DO UPDATE SET updated_at=EXCLUDED.updated_at, turns=EXCLUDED.turns`,
		strings.TrimSpace(item.ID), strings.TrimSpace(item.ProjectID), strings.TrimSpace(item.UserID),
		item.Title, item.CreatedAt, now, item.Turns)
	return err
}

func (s *Store) AppendAssistantMessage(message assistant.Message) error {
	if message.CreatedAt.IsZero() {
		message.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.Exec(
		`INSERT INTO assistant_messages (id, conversation_id, role, content, created_at)
		 VALUES ($1,$2,$3,$4,$5)`,
		strings.TrimSpace(message.ID), strings.TrimSpace(message.ConversationID),
		strings.TrimSpace(message.Role), message.Content, message.CreatedAt)
	return err
}

func (s *Store) ListAssistantMessages(conversationID string, limit int) ([]assistant.Message, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.Query(
		`SELECT id, conversation_id, role, content, created_at
		 FROM assistant_messages WHERE conversation_id=$1
		 ORDER BY created_at ASC LIMIT $2`,
		strings.TrimSpace(conversationID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []assistant.Message{}
	for rows.Next() {
		var item assistant.Message
		if err := rows.Scan(&item.ID, &item.ConversationID, &item.Role, &item.Content, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Delete removes a thread and its turns.
//
// The messages go with it rather than being left for a cascade to handle: a
// transcript that survives the conversation it belonged to is exactly the
// thing nobody knows how to delete, which is why they were not persisted in
// the first place.
func (s *Store) DeleteAssistantConversation(id string) error {
	id = strings.TrimSpace(id)
	if _, err := s.db.Exec(`DELETE FROM assistant_messages WHERE conversation_id=$1`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM assistant_conversations WHERE id=$1`, id)
	return err
}

// DeleteByProject is the other half of keeping them: a conversation is a
// project asset and goes when the project goes.
func (s *Store) DeleteAssistantConversationsByProject(projectID string) error {
	projectID = strings.TrimSpace(projectID)
	if _, err := s.db.Exec(
		`DELETE FROM assistant_messages WHERE conversation_id IN
		 (SELECT id FROM assistant_conversations WHERE project_id=$1)`, projectID); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM assistant_conversations WHERE project_id=$1`, projectID)
	return err
}

type assistantConversationScanner interface {
	Scan(dest ...any) error
}

func scanAssistantConversation(row assistantConversationScanner) (assistant.Conversation, error) {
	var item assistant.Conversation
	err := row.Scan(&item.ID, &item.ProjectID, &item.UserID, &item.Title,
		&item.CreatedAt, &item.UpdatedAt, &item.Turns)
	return item, err
}
