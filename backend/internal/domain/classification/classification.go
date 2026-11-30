// Package classification holds an installation's own words for how sensitive
// its data is, and the one property the platform enforces on them.
//
// Until 2026-11-30 there was no vocabulary at all. A dataset carried a
// `classification` string, and the constructor coerced it:
//
//	if classification != "hds" {
//	    classification = "non-hds"
//	}
//
// So the field was a boolean wearing a string's clothes, and the whole
// regulated-data apparatus - the read-only co-mount, the refused download,
// the nightly fingerprint crossing, the assistant that will not read - keyed
// off the literal "hds" in thirty-one places.
//
// That machinery was never about health data. It is about data an
// installation has decided must not leave a boundary, and health data was
// simply the first boundary we were asked to hold. A bank evaluating the
// platform has the same need under other words - C4, secret bancaire,
// diffusion restreinte - and would have been told "this is a healthcare
// product" by the labels on the screen.
//
// So the levels are declared by the installation, not shipped by us. What
// ships is an example: HDS, C4 - Secret, Standard. The next client's words
// are theirs, and adding them costs a row rather than a release.
//
// # What is deliberately not here
//
// There is one regime, not a graduated one. Every regulated level gets the
// same rules, and the screen says so next to the choice, because somebody
// picking "C4 - Secret" and watching it behave exactly like "C3" deserves to
// have been told rather than to discover it. Graduating the rules - writing
// from one level into another, which is the first thing a bank asks - needs
// a matrix between levels and is a different design. It is not pretended
// here.
package classification

import (
	"sort"
	"strings"
)

// Level is one entry in an installation's classification scheme.
type Level struct {
	// Key is what a dataset stores and what the API speaks. Lowercase and
	// stable: renaming the Label is a display change, renaming the Key is a
	// migration.
	Key string `json:"key"`
	// Label is what a person reads, in the installation's own vocabulary.
	Label string `json:"label"`
	// Regulated is the only property the platform enforces on. True means
	// every rule that used to say "hds" now applies to this level.
	Regulated bool `json:"regulated"`
	// Description says what the level covers, shown where the choice is made
	// and where a rule refuses something because of it.
	Description string `json:"description"`
	// Position orders the list on screen, most sensitive first.
	Position int `json:"position"`
}

// StandardKey is the level that carries no rule at all.
//
// It is named "standard" and not "confidentiel", deliberately. This is the
// category the co-mount rule turns read-only *because* it is unprotected; a
// name that sounds protected would invert the reader's model of it. And in a
// bank "confidentiel" is itself a regulated level, so the same word would
// have meant "protected" to the client and "unprotected" to the platform -
// which is the kind of collision an audit finds.
const StandardKey = "standard"

// LegacyUnregulatedKey is what every non-health dataset carried before the
// vocabulary existed. Migrated to StandardKey, and still recognised on the
// way in so an old client or a stored manifest does not break.
const LegacyUnregulatedKey = "non-hds"

// RegulatedHealthKey is the health level. It keeps its old key so that no
// dataset, snapshot or audit line has to be rewritten.
const RegulatedHealthKey = "hds"

// Seed is the scheme a fresh installation starts with: the one we are
// certified for, the one the first bank asked for, and the absence of both.
//
// It is a starting point and not a fixture. An installation that classifies
// differently edits the list, and the platform has no opinion beyond the
// Regulated flag.
func Seed() []Level {
	return []Level{
		{Key: RegulatedHealthKey, Label: "HDS", Regulated: true, Position: 10,
			Description: "Données de santé à caractère personnel, hébergées chez un hébergeur certifié."},
		{Key: "c4-secret", Label: "C4 — Secret", Regulated: true, Position: 20,
			Description: "Donnée dont la divulgation causerait un préjudice grave : secret bancaire, secret des affaires."},
		{Key: StandardKey, Label: "Standard", Regulated: false, Position: 90,
			Description: "Aucune règle particulière. C'est ce que reçoit une donnée qui n'a pas été classée."},
	}
}

// Normalise cleans a key as it arrives, and maps the one legacy value.
//
// An empty key is the unregulated level rather than an error: a dataset
// created by a client that does not know about levels must land somewhere,
// and it must land on the side that carries no promise.
func Normalise(key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	switch key {
	case "":
		return StandardKey
	case LegacyUnregulatedKey:
		return StandardKey
	default:
		return key
	}
}

// Set is an installation's scheme, ready to answer the only question the
// enforcement code asks.
type Set struct {
	levels map[string]Level
	order  []Level
}

// NewSet builds the lookup. Unknown keys answer "not regulated", which is the
// safe direction for a *rule* but the unsafe one for a *promise* - so the
// handlers that create a dataset refuse a level the scheme does not declare,
// rather than silently downgrading it.
func NewSet(levels []Level) Set {
	byKey := make(map[string]Level, len(levels))
	ordered := make([]Level, 0, len(levels))
	for _, level := range levels {
		level.Key = Normalise(level.Key)
		if level.Key == "" {
			continue
		}
		if strings.TrimSpace(level.Label) == "" {
			level.Label = level.Key
		}
		byKey[level.Key] = level
		ordered = append(ordered, level)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Position != ordered[j].Position {
			return ordered[i].Position < ordered[j].Position
		}
		return ordered[i].Label < ordered[j].Label
	})
	return Set{levels: byKey, order: ordered}
}

// IsRegulated is the question the whole apparatus turns on.
//
// It replaces `classification == "hds"`. An installation that has declared
// nothing still answers correctly for the seeded keys, because Seed is what
// the store writes on first start.
func (s Set) IsRegulated(key string) bool {
	level, found := s.levels[Normalise(key)]
	return found && level.Regulated
}

// Declared reports whether this key is one the installation knows. A dataset
// may not be created with a level nobody declared: the label would promise a
// policy that does not exist.
func (s Set) Declared(key string) bool {
	_, found := s.levels[Normalise(key)]
	return found
}

// Label is the installation's word for a key, for a screen or a refusal
// message. An undeclared key answers with itself rather than with an empty
// string: a message that names nothing helps nobody.
func (s Set) Label(key string) string {
	key = Normalise(key)
	if level, found := s.levels[key]; found {
		return level.Label
	}
	return key
}

// Levels returns the scheme in display order.
func (s Set) Levels() []Level {
	out := make([]Level, len(s.order))
	copy(out, s.order)
	return out
}

// RegulatedKeys lists the levels that carry the rules, for a query that has
// to select on them rather than ask per row.
func (s Set) RegulatedKeys() []string {
	keys := make([]string, 0, len(s.order))
	for _, level := range s.order {
		if level.Regulated {
			keys = append(keys, level.Key)
		}
	}
	return keys
}
