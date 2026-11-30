package postgres

import (
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/classification"
)

// ListClassifications returns the scheme this installation has declared.
//
// An empty table answers with the seed rather than with nothing. A platform
// that has never been configured must still enforce the rules it enforced
// yesterday: returning an empty list would make every lookup answer "not
// regulated", which is the one failure mode ADR-061 says must never happen
// silently.
func (s *Store) ListClassifications() ([]classification.Level, error) {
	rows, err := s.db.Query(`SELECT key, label, regulated, description, position FROM data_classifications ORDER BY position, label`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []classification.Level{}
	for rows.Next() {
		var level classification.Level
		if err := rows.Scan(&level.Key, &level.Label, &level.Regulated, &level.Description, &level.Position); err != nil {
			return nil, err
		}
		out = append(out, level)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return classification.Seed(), nil
	}
	return out, nil
}

// UpsertClassification writes one level, creating it or replacing its
// display. The key is the identity: changing a label is a display change,
// changing a key would orphan every dataset that stores it.
func (s *Store) UpsertClassification(level classification.Level) error {
	level.Key = classification.Normalise(level.Key)
	_, err := s.db.Exec(`
		INSERT INTO data_classifications (key, label, regulated, description, position)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (key) DO UPDATE SET
			label = EXCLUDED.label,
			regulated = EXCLUDED.regulated,
			description = EXCLUDED.description,
			position = EXCLUDED.position`,
		level.Key, level.Label, level.Regulated, level.Description, level.Position)
	return err
}

// SeedClassifications writes the shipped example on an installation that has
// none, and leaves an installation that has edited its own scheme alone.
//
// Called once at start. It is not an upsert of the seed: an administrator who
// renamed "HDS" or retired "C4 — Secret" must not find their change undone by
// the next restart.
func (s *Store) SeedClassifications() error {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM data_classifications`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	for _, level := range classification.Seed() {
		if err := s.UpsertClassification(level); err != nil {
			return err
		}
	}
	return nil
}
