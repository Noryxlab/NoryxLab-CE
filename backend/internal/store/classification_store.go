package store

import "github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/classification"

// ClassificationStore holds the levels an installation has declared.
//
// There is no Delete. A level that has been used names datasets, snapshot
// manifests and audit lines; removing it would leave those rows pointing at a
// word nobody can resolve, and the screen would stop being able to say why a
// mount went read-only. Retiring a level is Update with Regulated flipped or
// Position pushed down, which keeps the history readable.
type ClassificationStore interface {
	List() ([]classification.Level, error)
	Upsert(level classification.Level) error
}
