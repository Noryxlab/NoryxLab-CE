package memory

import (
	"sync"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/classification"
)

// ClassificationStore holds an installation's levels in memory.
//
// It starts seeded rather than empty, for the same reason the Postgres
// implementation answers an empty table with the seed: a platform with no
// declared scheme must still enforce what it enforced yesterday. An empty
// list would make every lookup answer "not regulated", which is exactly the
// silent failure ADR-061 refuses.
type ClassificationStore struct {
	mu    sync.RWMutex
	items []classification.Level
}

func NewClassificationStore() *ClassificationStore {
	return &ClassificationStore{items: classification.Seed()}
}

func (s *ClassificationStore) List() ([]classification.Level, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]classification.Level, len(s.items))
	copy(out, s.items)
	return out, nil
}

func (s *ClassificationStore) Upsert(level classification.Level) error {
	level.Key = classification.Normalise(level.Key)
	s.mu.Lock()
	defer s.mu.Unlock()
	for index, existing := range s.items {
		if existing.Key == level.Key {
			s.items[index] = level
			return nil
		}
	}
	s.items = append(s.items, level)
	return nil
}
