package dataset

import (
	classificationpkg "github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/classification"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Dataset struct {
	ID          string `json:"id"`
	OwnerUserID string `json:"ownerUserId"`
	OwnerType   string `json:"ownerType"`
	OwnerID     string `json:"ownerId"`
	// OwnerName is what a screen shows. An organization is stored by its
	// identifier, which reads as nothing at all on a list.
	OwnerName string `json:"ownerName,omitempty"`
	// AdminVisible marks a row a platform administrator can see only because
	// they administer the platform - they hold no grant on it. Seeing
	// everything is real power over regulated data; the least it can do is say
	// when it is the reason something is on screen.
	AdminVisible   bool   `json:"adminVisible,omitempty"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	Bucket         string `json:"bucket"`
	Prefix         string `json:"prefix"`
	Provider       string `json:"provider"`
	Classification string `json:"classification"`
	Endpoint       string `json:"endpoint,omitempty"`
	Region         string `json:"region,omitempty"`
	AccessRole     string `json:"accessRole,omitempty"`
	// PathLayout is how this dataset's object paths are read: which level
	// holds the subject, the visit, the modality. Absent means the platform
	// falls back to the rule it had compiled in, which is what every dataset
	// declared before this used.
	PathLayout       *PathLayout `json:"pathLayout,omitempty"`
	CredentialName   string      `json:"-"`
	CredentialUserID string      `json:"-"`
	CreatedAt        time.Time   `json:"createdAt"`
	UpdatedAt        time.Time   `json:"updatedAt"`
}

type Access struct {
	DatasetID   string `json:"datasetId"`
	UserID      string `json:"userId,omitempty"`
	SubjectType string `json:"subjectType"`
	SubjectID   string `json:"subjectId"`
	// SubjectName is who that identifier belongs to, resolved for display.
	//
	// The permissions screen showed the raw identifier, so deciding whether
	// the right people had access to a health dataset meant reading four
	// UUIDs and knowing which was which. An access list nobody can read is an
	// access list nobody checks.
	SubjectName string    `json:"subjectName,omitempty"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type Subject struct {
	Type string
	ID   string
}

func New(ownerUserID, name, description, bucket, prefix, provider, classification, endpoint, region string) Dataset {
	now := time.Now().UTC()
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		provider = "minio"
	}
	// Le niveau est normalise, pas ecrase. Cette fonction ecrivait
	// `if classification != "hds" { classification = "non-hds" }`, ce qui
	// faisait du champ un booleen deguise en chaine : une installation ne
	// pouvait pas stocker "C4", non parce qu'on l'interdisait mais parce
	// qu'on le reecrivait. Le refus d'un niveau non declare appartient au
	// handler, qui connait le schema ; ici on nettoie. ADR-061.
	classification = classificationpkg.Normalise(classification)
	return Dataset{
		ID:               uuid.NewString(),
		OwnerUserID:      strings.TrimSpace(ownerUserID),
		OwnerType:        "user",
		OwnerID:          strings.TrimSpace(ownerUserID),
		CredentialUserID: strings.TrimSpace(ownerUserID),
		Name:             strings.TrimSpace(name),
		Description:      strings.TrimSpace(description),
		Bucket:           strings.TrimSpace(bucket),
		Prefix:           strings.Trim(strings.TrimSpace(prefix), "/"),
		Provider:         provider,
		Classification:   classification,
		Endpoint:         strings.TrimSpace(endpoint),
		Region:           strings.TrimSpace(region),
		CreatedAt:        now,
		UpdatedAt:        now,
	}
}
