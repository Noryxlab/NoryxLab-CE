package handlers

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/classification"
)

// The installation's classification scheme, cached.
//
// `isRegulated` used to be a string comparison, called on every attached
// dataset of every workspace, job, application and nightly scan. Making it a
// database read would put a query on the hot path of every launch, so the
// scheme is held in memory and refreshed on a short interval - it changes
// when an administrator edits it, which is rarely, and a minute of staleness
// cannot turn a regulated dataset into an unregulated one because a level's
// `regulated` flag is what gets edited last and least.
//
// The cache never answers empty. If the store fails, the previous scheme is
// kept; if there is no previous scheme, the shipped seed is used. Both are
// the same decision: a lookup that answered "nothing is regulated" would
// silently take every rule off, and that is the one failure ADR-061 says must
// never happen quietly.
const classificationCacheTTL = time.Minute

type classificationCache struct {
	mu      sync.RWMutex
	set     classification.Set
	fetched time.Time
	loaded  bool
}

func (c *classificationCache) current(load func() ([]classification.Level, error)) classification.Set {
	c.mu.RLock()
	if c.loaded && time.Since(c.fetched) < classificationCacheTTL {
		set := c.set
		c.mu.RUnlock()
		return set
	}
	c.mu.RUnlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded && time.Since(c.fetched) < classificationCacheTTL {
		return c.set
	}
	levels, err := load()
	if err != nil || len(levels) == 0 {
		if c.loaded {
			// Keep what we had. A failing store must not relax the rules.
			c.fetched = time.Now()
			return c.set
		}
		levels = classification.Seed()
	}
	c.set = classification.NewSet(levels)
	c.fetched = time.Now()
	c.loaded = true
	return c.set
}

func (c *classificationCache) invalidate() {
	c.mu.Lock()
	c.loaded = false
	c.mu.Unlock()
}

// classifications is the scheme every rule asks.
func (h Handlers) classifications() classification.Set {
	if h.classificationCache == nil {
		return classification.NewSet(classification.Seed())
	}
	return h.classificationCache.current(func() ([]classification.Level, error) {
		if h.classificationStore == nil {
			return classification.Seed(), nil
		}
		return h.classificationStore.List()
	})
}

// isRegulatedClassification replaces `classification == "hds"` everywhere.
//
// Named for what it asks rather than for the first answer we ever gave it:
// the apparatus around regulated data was never about health, it was about a
// boundary an installation decided to hold.
func (h Handlers) isRegulatedClassification(key string) bool {
	return h.classifications().IsRegulated(key)
}

// classificationLabel is the installation's own word, for a screen or for a
// refusal message - "en lecture seule parce que C4 — Secret est monté".
func (h Handlers) classificationLabel(key string) string {
	return h.classifications().Label(key)
}

// classificationDeclared reports whether the scheme knows this key.
//
// Creation uses this, not isRegulatedClassification: a dataset labelled with
// a word nobody declared would carry a policy that does not exist, and
// downgrading it silently is worse than refusing it loudly.
func (h Handlers) classificationDeclared(key string) bool {
	return h.classifications().Declared(key)
}

// normaliseClassification is what arrives from a client, cleaned. The one
// legacy value, "non-hds", becomes "standard" here as well as in the
// migration, so an old client keeps working.
func normaliseClassification(key string) string {
	return classification.Normalise(strings.TrimSpace(key))
}

// ListClassifications serves the installation's scheme.
//
// Served to every authenticated caller rather than to administrators only:
// the catalogue, the explorer, the launch sheet and the preview all need to
// know whether the level they are looking at is regulated, and a screen that
// cannot resolve its own label shows a key to a user. Nothing here is a
// secret - it is the vocabulary printed on every dataset in the catalogue.
func (h Handlers) ListClassifications(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireIdentity(w, r); !ok {
		return
	}
	levels := h.classifications().Levels()
	writeJSON(w, http.StatusOK, map[string]any{
		"items": levels,
		// Dit une fois, a l'endroit ou le client lit le schema, plutot que
		// repete sur chaque ecran : tous les niveaux reglementes recoivent le
		// meme regime. Quelqu'un qui choisit « C4 - Secret » et observe
		// exactement le comportement de « HDS » doit l'avoir lu, pas le
		// decouvrir. ADR-061.
		"singleRegime": true,
	})
}
