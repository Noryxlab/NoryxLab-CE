package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	classificationpkg "github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/classification"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/platformrole"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/objectstore"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/auth"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/access"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/dataset"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/secret"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/team"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/iam/keycloak"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/security"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/settings"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type createDatasetRequest struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	Bucket         string `json:"bucket"`
	Prefix         string `json:"prefix"`
	Provider       string `json:"provider"`
	Classification string `json:"classification"`
	Endpoint       string `json:"endpoint"`
	Region         string `json:"region"`
	AccessKey      string `json:"accessKey"`
	SecretKey      string `json:"secretKey"`
	// OwnerID names the organization a regulated dataset belongs to. Required
	// for an HDS classification and ignored otherwise: ordinary datasets
	// belong to whoever registered them, which is the behaviour every
	// installation already has.
	OwnerID string `json:"ownerId"`
}

type updateDatasetMetadataRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type datasetS3Credential struct {
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
}

type datasetObjectItem struct {
	Path         string    `json:"path"`
	Key          string    `json:"key"`
	Size         int64     `json:"size"`
	LastModified time.Time `json:"lastModified"`
	ContentType  string    `json:"contentType,omitempty"`
	// IsPrefix marks a folder. Without it the browser had to infer folders
	// from full keys, which only works when it has been handed every key in
	// the bucket - the thing that made this unusable on a real dataset.
	IsPrefix bool `json:"isPrefix,omitempty"`
}

type setDatasetAccessRequest struct {
	Role string `json:"role"`
}
type setDatasetOwnerRequest struct {
	OwnerType string `json:"ownerType"`
	OwnerID   string `json:"ownerId"`
}
type downloadDatasetObjectsRequest struct {
	Paths []string `json:"paths"`
}

type downloadDatasetObjectURLRequest struct {
	Path string `json:"path"`
}

type createDatasetFolderRequest struct {
	Path string `json:"path"`
}

func datasetObjectKey(item dataset.Dataset, objectPath string) (string, string) {
	rel := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(objectPath)), "/")
	key := rel
	if item.Prefix != "" {
		key = strings.Trim(item.Prefix, "/") + "/" + rel
	}
	return rel, key
}

func (h Handlers) datasetRole(item dataset.Dataset, identity auth.Identity) string {
	if item.OwnerType == "" {
		item.OwnerType = "user"
		item.OwnerID = item.OwnerUserID
	}
	for _, subject := range h.datasetSubjects(identity) {
		if strings.EqualFold(item.OwnerType, subject.Type) && strings.EqualFold(item.OwnerID, subject.ID) {
			return "owner"
		}
	}
	// Un magasin absent veut dire "aucun droit nominatif", pas un plantage :
	// le proprietaire se lit sans lui, et une installation qui n'a pas encore
	// sa base ne doit pas tomber sur cette ligne.
	if h.datasetStore == nil {
		return ""
	}
	// Les octrois explicites comptent les organisations, la propriete non.
	//
	// Un octroi est un acte : quelqu'un a decide que telle organisation lit
	// cette donnee, et l'ecran le propose. Il ne se lisait plus - la liste
	// des sujets avait perdu les organisations pour fermer l'heritage de
	// propriete - donc la plateforme acceptait un droit, l'affichait dans la
	// matrice, et ne l'appliquait pas. L'heritage ferme est celui de la
	// propriete ; ce qui est donne nommement s'applique.
	best := ""
	for _, subject := range h.datasetGrantSubjects(identity) {
		access, found, err := h.datasetStore.GetAccess(item.ID, subject.Type, subject.ID)
		if err == nil && found && (access.Role == "writer" || best == "") {
			best = access.Role
		}
	}
	return best
}

func (h Handlers) datasetSubjects(identity auth.Identity) []dataset.Subject {
	subjects := []dataset.Subject{{Type: "user", ID: identity.UserID()}}
	for _, teamID := range h.callerTeamIDs(identity) {
		subjects = append(subjects, dataset.Subject{Type: "team", ID: teamID})
	}
	// Et c'est tout : une organisation ne donne aucun droit sur la donnee.
	//
	// Elle en donnait le droit le plus fort - proprietaire, donc lecture,
	// ecriture, suppression et distribution des droits - a chacun de ses
	// membres. Le 2026-10-23 on a exige une equipe, ce qui fermait le cas du
	// nouveau venu sans rien dire du modele ; la suite est celle-ci : une
	// organisation possede, et posseder n'est pas lire. Ce qui se lit se
	// donne, nominativement ou a une equipe, et se relit dans la matrice des
	// acces.
	return subjects
}

// datasetGrantSubjects is who an explicit grant can reach this caller
// through: themselves, their teams, and the organizations they belong to.
//
// Belonging appears here and nowhere else, because a grant to an organization
// is an act: somebody decided that everyone at Essilor may read this, and the
// screen says so. What belonging must never do is confer a right nobody
// granted - which is why it is absent from the two lists either side of this
// one.
func (h Handlers) datasetGrantSubjects(identity auth.Identity) []dataset.Subject {
	subjects := h.datasetSubjects(identity)
	for _, organizationID := range h.callerOrganizationIDs(identity) {
		subjects = append(subjects, dataset.Subject{Type: "organization", ID: organizationID})
	}
	return subjects
}

// datasetAdminSubjects is who this caller administers for: themselves, their
// teams, and the organizations that named them an administrator.
//
// Administering is transferring, renaming, deleting and deciding who reads.
// It used to follow from belonging to the owning organization, which confused
// a fact with a right: on this platform nine datasets out of twelve are owned
// by an organization, so every member of one administered health data from
// the day their account was created. An organization now names its
// administrators, and until it names somebody only a platform administrator
// acts for it.
//
// The other half of the split still holds: administering is not reading. The
// person who runs Essilor's data may hand a bucket to a team without opening
// a single file in it.
func (h Handlers) datasetAdminSubjects(identity auth.Identity) []dataset.Subject {
	subjects := h.datasetSubjects(identity)
	for _, organizationID := range h.administeredOrganizationIDs(identity) {
		subjects = append(subjects, dataset.Subject{Type: "organization", ID: organizationID})
	}
	return subjects
}

// canAdministerDataset reports whether this caller may transfer, rename,
// delete the dataset or decide who reads it - and says nothing about whether
// they may read it themselves.
func (h Handlers) canAdministerDataset(item dataset.Dataset, identity auth.Identity) bool {
	if h.isGlobalAdmin(identity) {
		return true
	}
	ownerType, ownerID := item.OwnerType, item.OwnerID
	if ownerType == "" {
		ownerType, ownerID = "user", item.OwnerUserID
	}
	for _, subject := range h.datasetAdminSubjects(identity) {
		if strings.EqualFold(ownerType, subject.Type) && strings.EqualFold(ownerID, subject.ID) {
			return true
		}
	}
	return false
}

// canSeeDataset is what a catalogue and a permissions screen need: the object
// exists, here is who owns it and who was granted it. It does not open a
// single byte - that is canReadDataset.
func (h Handlers) canSeeDataset(item dataset.Dataset, identity auth.Identity) bool {
	return h.datasetAvailableInEdition(item) && (h.canReadDataset(item, identity) || h.canAdministerDataset(item, identity))
}

func (h Handlers) datasetAvailableInEdition(item dataset.Dataset) bool {
	return !h.isRegulatedClassification(item.Classification) || h.regulatedDatasetsAvailable()
}

func (h Handlers) featureEnabled(feature string) bool {
	return h.editionHooks.Feature != nil && h.editionHooks.Feature.Enabled(feature)
}

func (h Handlers) filterDatasetsForEdition(items []dataset.Dataset) []dataset.Dataset {
	out := make([]dataset.Dataset, 0, len(items))
	for _, item := range items {
		if h.datasetAvailableInEdition(item) {
			out = append(out, item)
		}
	}
	return out
}

func (h Handlers) canReadDataset(item dataset.Dataset, identity auth.Identity) bool {
	return h.datasetAvailableInEdition(item) && (h.isGlobalAdmin(identity) || h.datasetRole(item, identity) != "")
}

func (h Handlers) canWriteDataset(item dataset.Dataset, identity auth.Identity) bool {
	if !h.datasetAvailableInEdition(item) {
		return false
	}
	role := h.datasetRole(item, identity)
	return h.isGlobalAdmin(identity) || role == "owner" || role == "writer"
}

func (h Handlers) canManageDatasetAccess(item dataset.Dataset, identity auth.Identity) bool {
	if !h.datasetAvailableInEdition(item) {
		return false
	}
	if h.isRegulatedClassification(item.Classification) {
		return h.isGlobalAdmin(identity)
	}
	return h.canAdministerDataset(item, identity)
}

var bucketNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

func (h Handlers) ListDatasets(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	items, err := h.datasetsVisibleTo(identity)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list datasets"})
		return
	}
	visible := h.filterDatasetsForEdition(items)
	h.nameDatasetOwners(visible)
	writeJSON(w, http.StatusOK, map[string]any{"items": visible})
}

func (h Handlers) CreateDataset(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	// La matrice decide (ADR-049).
	if !h.requireCapability(w, identity, platformrole.CreateDataset) {
		return
	}
	userID := identity.UserID()
	var req createDatasetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON payload"})
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}
	req.Provider = strings.ToLower(strings.TrimSpace(req.Provider))
	req.Classification = strings.ToLower(strings.TrimSpace(req.Classification))
	if req.Provider == "" {
		req.Provider = "minio"
	}
	if req.Provider == "clever-cloud" {
		req.Provider = "s3"
	}
	if req.Provider != "minio" && req.Provider != "s3" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider must be minio or s3"})
		return
	}
	// Un niveau que le schema ne declare pas est refuse, et non ramene au
	// niveau sans regle. Retrograder en silence donnerait a l'appelant une
	// etiquette qui ne promet rien alors qu'il en demandait une qui promet -
	// et personne ne verrait l'ecart. ADR-061.
	req.Classification = normaliseClassification(req.Classification)
	if !h.classificationDeclared(req.Classification) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "unknown classification level: " + req.Classification,
		})
		return
	}
	if h.isRegulatedClassification(req.Classification) && !h.regulatedDatasetsAvailable() {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "managing regulated datasets requires NoryxLab Enterprise Edition"})
		return
	}
	// Enregistrer de la donnee reglementee est une fonction de la matrice,
	// plus un droit fige sur le role d'annuaire : une installation la confie
	// a un data steward nomme par une ligne a elle, sans lui donner la
	// plateforme. L'administrateur la detient toujours.
	if h.isRegulatedClassification(req.Classification) && !h.requireCapability(w, identity, platformrole.RegisterRegulatedDataset) {
		return
	}
	if h.isRegulatedClassification(req.Classification) && strings.TrimSpace(req.OwnerID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "a regulated dataset belongs to an organization: name one as its owner",
		})
		return
	}
	if req.Provider == "minio" && h.isRegulatedClassification(req.Classification) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a regulated dataset must use a dedicated external S3 connection, not the platform's own store"})
		return
	}
	if req.Provider != "minio" {
		if strings.TrimSpace(req.Bucket) == "" || strings.TrimSpace(req.Endpoint) == "" || strings.TrimSpace(req.AccessKey) == "" || strings.TrimSpace(req.SecretKey) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "endpoint, bucket, accessKey, and secretKey are required for external S3 datasets"})
			return
		}
		if strings.TrimSpace(h.secretsMasterKey) == "" {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "secrets encryption key is not configured"})
			return
		}
	}
	item := dataset.New(userID, req.Name, req.Description, req.Bucket, req.Prefix, req.Provider, req.Classification, req.Endpoint, req.Region)
	if h.isRegulatedClassification(req.Classification) {
		organization, found := h.resolveOrganization(strings.TrimSpace(req.OwnerID))
		if !found {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no organization named " + req.OwnerID})
			return
		}
		item.OwnerType = "organization"
		item.OwnerID = organization.ID
	}
	if item.Bucket == "" {
		item.Bucket = "noryx-ds-" + sanitizeK8sName(item.ID)
	}
	if !bucketNamePattern.MatchString(item.Bucket) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid bucket name"})
		return
	}
	client := h.minioClient
	region := h.minioRegion
	var err error
	var credentialItem secret.Secret
	if item.Provider != "minio" {
		client, err = newDedicatedDatasetS3Client(item.Endpoint, item.Region, req.AccessKey, req.SecretKey)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		region = item.Region
	}
	if client != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		// Built from the credentials in this request, which are not stored
		// yet - so the client is constructed here and wrapped, rather than
		// resolved through datasetObjectStore.
		store := objectstore.NewS3(client, region)
		exists, err := store.BucketExists(ctx, item.Bucket)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "dataset bucket check failed: " + err.Error()})
			return
		}
		if !exists && item.Provider == "minio" {
			err = store.MakeBucket(ctx, item.Bucket, region)
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "dataset bucket creation failed: " + err.Error()})
				return
			}
		} else if !exists {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "external S3 bucket does not exist or is not accessible with the configured service profile"})
			return
		}
	}
	if item.Provider != "minio" {
		credentialPayload, err := json.Marshal(datasetS3Credential{AccessKey: req.AccessKey, SecretKey: req.SecretKey})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to prepare S3 credentials"})
			return
		}
		encrypted, err := security.EncryptString(h.secretsMasterKey, string(credentialPayload))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to encrypt S3 credentials"})
			return
		}
		item.CredentialName = "dataset-s3-" + item.ID
		credentialItem = secret.New(userID, item.CredentialName, "dataset-s3", encrypted)
		if err := h.secretStore.Upsert(credentialItem); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to store encrypted S3 credentials"})
			return
		}
	}
	if err := h.datasetStore.Create(item); err != nil {
		if item.CredentialName != "" {
			_ = h.secretStore.Delete(userID, item.CredentialName)
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create dataset"})
		return
	}
	// Created for an organization: its members get what its policy says.
	if item.OwnerType == "organization" {
		h.applyMembershipGrant(item.OwnerID, "writer", h.datasetGrantWriter(item.ID))
	}
	h.emitAdvancedAudit(r, identity.UserID(), "dataset.create", "dataset", item.ID, "", "success", "", map[string]any{
		"name": item.Name, "provider": item.Provider, "classification": item.Classification, "bucket": item.Bucket,
	})
	writeJSON(w, http.StatusCreated, item)
}

func (h Handlers) UpdateDatasetMetadata(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	datasetID := strings.TrimSpace(r.PathValue("datasetID"))
	if datasetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "datasetID is required"})
		return
	}
	item, found, err := h.datasetStore.GetByID(datasetID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read dataset"})
		return
	}
	if !found || !h.datasetAvailableInEdition(item) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	if !h.canManageDatasetAccess(item, identity) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "dataset owner or global admin role required to update this dataset"})
		return
	}
	var req updateDatasetMetadataRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON payload"})
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}
	description := strings.TrimSpace(req.Description)
	if err := h.datasetStore.UpdateMetadata(datasetID, req.Name, description); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to update dataset"})
		return
	}
	item.Name = req.Name
	item.Description = description
	item.UpdatedAt = time.Now().UTC()
	h.emitAdvancedAudit(r, identity.UserID(), "dataset.update", "dataset", item.ID, "", "success", "", map[string]any{
		"name": item.Name,
	})
	writeJSON(w, http.StatusOK, item)
}

// datasetUploadBody prepares the request body to be streamed into storage.
//
// Two things happen here that did not before. Too large is refused rather than
// trimmed: the body used to be read through an io.LimitReader capped at 512 MB,
// which does not fail on a larger one - it stops. A 600 MB study was stored as
// its first 512 MB, answered 200, and went into the audit trail as a success.
// On a regulated dataset that is a corrupted record nobody has any reason to go
// looking for.
//
// And it is streamed rather than buffered: io.ReadAll held the whole object in
// the backend's heap, so three people uploading at once cost three times the
// object in a pod that serves everything else as well. What that produces is
// not a failed upload, it is a platform that disappears.
//
// MaxBytesReader stays on the stream because Content-Length is a claim the
// caller makes, not a fact. A size of -1 tells the storage client to send in
// parts, which is also how a body with no declared length is handled: unknown
// is not a reason to buffer it.
func datasetUploadBody(w http.ResponseWriter, r *http.Request) (io.ReadCloser, int64, bool) {
	if r.ContentLength > maxDatasetObjectBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{
			"error": fmt.Sprintf("this object is larger than the %d GiB an upload may carry",
				maxDatasetObjectBytes>>30)})
		return nil, 0, false
	}
	size := r.ContentLength
	if size < 0 {
		size = -1
	}
	// The stream is held to the tighter of the two limits: what the caller
	// declared, or the ceiling when they declared nothing. Storage reads
	// exactly the declared count anyway, so this changes no honest upload - it
	// means a caller who announces a kilobyte and sends a gigabyte is stopped
	// at the kilobyte rather than at five gibibytes.
	ceiling := int64(maxDatasetObjectBytes)
	if size > 0 {
		ceiling = size
	}
	return http.MaxBytesReader(w, r.Body, ceiling), size, true
}

// datasetUploadDeadline scales the timeout to what is actually being sent.
//
// A flat two minutes was enough for the uploads the web page makes and cut off
// anything large over an ordinary link, leaving a part-written object and a
// caller who had waited for it. One second per megabyte is roughly 8 Mb/s, slow
// enough to be a genuine timeout rather than a speed limit.
func datasetUploadDeadline(size int64) time.Duration {
	deadline := 2 * time.Minute
	if size > 0 {
		deadline += time.Duration(size/(1<<20)) * time.Second
	}
	return deadline
}

// maxDatasetObjectBytes is the largest single object an upload may carry.
//
// Five gibibytes is the ceiling a single S3 PUT accepts; beyond it a client
// has to compose the object from parts, which is a different conversation than
// a size limit. The previous cap was 512 MB, unstated and enforced by
// truncation.
const maxDatasetObjectBytes = 5 << 30

func (h Handlers) PutDatasetObject(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	datasetID := strings.TrimSpace(r.PathValue("datasetID"))
	objectPath := strings.TrimSpace(r.PathValue("path"))
	objectPath = strings.TrimPrefix(path.Clean("/"+objectPath), "/")
	if datasetID == "" || objectPath == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "datasetID and object path are required"})
		return
	}
	item, found, err := h.datasetStore.GetByID(datasetID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read dataset"})
		return
	}
	if !found || !h.canSeeDataset(item, identity) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	// A reader is told they may not write, rather than told the dataset does
	// not exist.
	//
	// Both answers were 404, which is right when the point is to hide that
	// something exists - and pointless here, since the person is looking at
	// the file in the explorer when they press save. "Dataset not found" on a
	// dataset visibly open on screen reads as a platform fault, and the one
	// thing it does not say is the true thing: this is somebody else's data
	// and you hold Read on it.
	if !h.canWriteDataset(item, identity) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "write access on this dataset is required"})
		return
	}
	store, err := h.datasetObjectStore(item)
	if err != nil || store == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": datasetS3Error(err)})
		return
	}
	fullKey := objectPath
	if item.Prefix != "" {
		fullKey = strings.Trim(item.Prefix, "/") + "/" + objectPath
	}
	body, size, ok := datasetUploadBody(w, r)
	if !ok {
		h.emitAdvancedAudit(r, identity.UserID(), "dataset.object.upload", "dataset", item.ID, "", "failure", "payload_too_large", datasetTransferAuditDetails(item, objectPath, r.ContentLength))
		return
	}
	defer body.Close()
	contentType := strings.TrimSpace(r.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	ctx, cancel := context.WithTimeout(r.Context(), datasetUploadDeadline(size))
	defer cancel()
	info, err := store.Put(ctx, item.Bucket, fullKey, body, size, contentType)
	if err != nil {
		// A caller who understated Content-Length is stopped by the reader
		// above, and that surfaces here as a failed upload. It is the caller's
		// mistake, not the storage's, so it is worth saying which.
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			h.emitAdvancedAudit(r, identity.UserID(), "dataset.object.upload", "dataset", item.ID, "", "failure", "payload_too_large", datasetTransferAuditDetails(item, objectPath, size))
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{
				"error": fmt.Sprintf("this object is larger than the %d GiB an upload may carry",
					maxDatasetObjectBytes>>30)})
			return
		}
		h.emitAdvancedAudit(r, identity.UserID(), "dataset.object.upload", "dataset", item.ID, "", "failure", "s3_upload_failed", datasetTransferAuditDetails(item, objectPath, size))
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "dataset upload failed: " + err.Error()})
		return
	}
	// What storage accepted, not what the caller announced: the audit trail of
	// a regulated dataset should record the object that exists.
	h.emitAdvancedAudit(r, identity.UserID(), "dataset.object.upload", "dataset", item.ID, "", "success", "", datasetTransferAuditDetails(item, objectPath, info.Size))
	writeJSON(w, http.StatusCreated, map[string]any{"bucket": item.Bucket, "key": fullKey, "size": info.Size})
}

func (h Handlers) CreateDatasetFolder(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	item, found, err := h.datasetStore.GetByID(strings.TrimSpace(r.PathValue("datasetID")))
	if err != nil || !found || !h.canWriteDataset(item, identity) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	var req createDatasetFolderRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	rel := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(req.Path)), "/")
	if rel == "" || rel == "." {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "folder path is required"})
		return
	}
	key := rel + "/"
	if item.Prefix != "" {
		key = strings.Trim(item.Prefix, "/") + "/" + key
	}
	store, err := h.datasetObjectStore(item)
	if err != nil || store == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": datasetS3Error(err)})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if _, err := store.Put(ctx, item.Bucket, key, bytes.NewReader(nil), 0, "application/x-directory"); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "dataset folder creation failed: " + err.Error()})
		return
	}
	// Removing objects was named and adding a folder was not, which is the
	// asymmetry that makes a trail unreadable: the same tree, one half of its
	// changes recorded.
	h.emitAudit(r, identity.UserID(), "dataset.folder.created", "dataset", item.ID, "", "success", "", map[string]any{
		"path":           rel + "/",
		"classification": item.Classification,
	})
	writeJSON(w, http.StatusCreated, map[string]string{"path": rel + "/"})
}

// datasetDeletePasses bounds the retries described below. Four passes clear
// four thousand objects against a provider that hands back a thousand at a
// time, and a folder larger than that finishes on the next request rather than
// holding this one open indefinitely.
const datasetDeletePasses = 4

// datasetDeleteBatchSize is what one bulk removal carries. A thousand is what
// the S3 multi-object delete takes in a single request, so a larger number
// would be split underneath anyway and a smaller one multiplies round trips.
const datasetDeleteBatchSize = 1000

func (h Handlers) DeleteDatasetObject(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	item, found, err := h.datasetStore.GetByID(strings.TrimSpace(r.PathValue("datasetID")))
	if err != nil || !found || !h.canWriteDataset(item, identity) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	rel, key := datasetObjectKey(item, r.PathValue("path"))
	if rel == "" || rel == "." {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "object path is required"})
		return
	}
	store, err := h.datasetObjectStore(item)
	if err != nil || store == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": datasetS3Error(err)})
		return
	}
	// What was removed, in the journal, rather than only that a DELETE was
	// answered 204.
	//
	// The generic mutation audit records r.URL.Path, which drops the query
	// string - so deleting one key and sweeping three thousand objects under a
	// prefix produced the same line. On a regulated bucket that is the
	// difference between a correction and an incident, and "who deleted the
	// PREMYOM copy, and how much of it" has to be answerable from the record
	// rather than from the person who did it.
	if r.URL.Query().Get("recursive") != "true" {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		if err := store.Remove(ctx, item.Bucket, key); err != nil {
			h.emitAudit(r, identity.UserID(), "dataset.objects.deleted", "dataset", item.ID, "",
				"failure", "removal_failed", map[string]any{"recursive": false, "path": rel})
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "dataset object deletion failed: " + err.Error()})
			return
		}
		h.emitAudit(r, identity.UserID(), "dataset.objects.deleted", "dataset", item.ID, "",
			"success", "", map[string]any{
				"recursive": false, "path": rel, "objects": 1,
				"classification": item.Classification, "bucket": item.Bucket,
			})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// A folder is a bulk operation and needs a budget to match.
	//
	// Two minutes was the interactive figure, and against Cellar it bought
	// about a thousand objects: deleting an obsolete 50 GiB copy stopped a
	// third of the way through and reported "context deadline exceeded",
	// which reads as a fault rather than as a time limit. Eight minutes sits
	// inside the ten HAProxy allows a request in front of this, so the
	// deadline that bites is ours and its message is ours to write.
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Minute)
	defer cancel()

	prefix := strings.TrimSuffix(key, "/") + "/"

	// Swept in passes, because the provider drops the connection between
	// batches.
	//
	// minio-go sends multi-object deletes a thousand at a time and abandons
	// the whole sweep on the first error. Removing a folder of 3 237 objects
	// came back "unexpected EOF" having deleted exactly 1001, twice running -
	// and the third attempt then swept 1235 in one go and finished. So the
	// connection dies at a batch boundary rather than after the first batch:
	// it is a flaky connection landing on a seam, not a limit, and the twice
	// identical figure was the seam rather than a rule.
	//
	// Which is the argument for retrying rather than for batching smaller. The
	// listing is walked afresh each pass, so a pass that dies costs only the
	// time to list again, and somebody is not asked to keep clicking.
	//
	// A pass that removes nothing ends it, so an error that is not transient
	// stops after one wasted listing instead of looping.
	removed := 0
	var removedBytes int64
	var lastErr *objectstore.RemoveFailure
	for pass := 0; pass < datasetDeletePasses; pass++ {
		before := removed
		lastErr = nil
		// Removed in batches of a thousand, which is what the protocol
		// underneath does anyway, and counted as they are handed over: a
		// figure produced afterwards would be what is left rather than what
		// went. A batch is held as keys rather than as a channel feeding a
		// channel - same bound, one goroutine fewer, and an error that stops
		// the walk instead of a pipeline to drain.
		batch := make([]string, 0, datasetDeleteBatchSize)
		var batchBytes int64
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			if err := store.RemoveAll(ctx, item.Bucket, batch); err != nil {
				return err
			}
			removed += len(batch)
			removedBytes += batchBytes
			batch, batchBytes = batch[:0], 0
			return nil
		}
		listErr := store.List(ctx, item.Bucket, objectstore.ListOptions{Prefix: prefix, Recursive: true},
			func(object objectstore.Object) error {
				batch = append(batch, object.Path)
				batchBytes += object.Size
				if len(batch) < datasetDeleteBatchSize {
					return nil
				}
				return flush()
			})
		if listErr == nil {
			listErr = flush()
		}
		failed := listErr != nil
		if failed {
			if !errors.As(listErr, &lastErr) {
				lastErr = &objectstore.RemoveFailure{Err: listErr}
			}
		}
		if !failed {
			break
		}
		log.Printf("dataset %s: pass %d of the recursive delete of %q stopped after %d objects on %q: %v",
			item.ID, pass+1, rel, removed, lastErr.Key, lastErr.Err)
		if ctx.Err() != nil || removed == before {
			// Partial by definition: some objects are already gone. The count
			// says how far it got, which is what somebody resuming needs, and
			// the provider's own message goes in with it - a deletion that
			// stopped halfway through 50 GiB of health data once left
			// "removal failed" and nothing else in the journal.
			details := map[string]any{
				"recursive": true, "path": rel, "objects": removed, "bytes": removedBytes,
				"classification": item.Classification, "bucket": item.Bucket,
				"passes": pass + 1,
			}
			if lastErr != nil && lastErr.Err != nil {
				details["failedObject"] = lastErr.Key
				details["providerError"] = lastErr.Err.Error()
			}
			h.emitAudit(r, identity.UserID(), "dataset.objects.deleted", "dataset", item.ID, "",
				"failure", "removal_failed", details)
			if ctx.Err() != nil {
				// Running out of time is not a failure of the deletion, it is
				// the deletion being longer than one request. Said as what it
				// is, with the count, because running it again finishes the
				// job and nothing in "context deadline exceeded" says so.
				writeJSON(w, http.StatusGatewayTimeout, map[string]any{
					"error": fmt.Sprintf(
						"deleted %d objects before the time limit; run the deletion again to continue where it stopped",
						removed),
					"objects": removed, "complete": false,
				})
				return
			}
			writeJSON(w, http.StatusBadGateway, map[string]string{
				"error": "dataset folder deletion failed: " + lastErr.Error()})
			return
		}
	}
	_ = store.Remove(ctx, item.Bucket, prefix)
	h.emitAudit(r, identity.UserID(), "dataset.objects.deleted", "dataset", item.ID, "",
		"success", "", map[string]any{
			"recursive": true, "path": rel, "objects": removed, "bytes": removedBytes,
			"classification": item.Classification, "bucket": item.Bucket,
		})
	w.WriteHeader(http.StatusNoContent)
}

func (h Handlers) ListDatasetObjects(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	datasetID := strings.TrimSpace(r.PathValue("datasetID"))
	if datasetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "datasetID is required"})
		return
	}
	item, found, err := h.datasetStore.GetByID(datasetID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read dataset"})
		return
	}
	if !found || !h.canReadDataset(item, identity) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	store, err := h.datasetObjectStore(item)
	if err != nil || store == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": datasetS3Error(err)})
		return
	}

	// One directory at a time.
	//
	// This listed the whole bucket, recursively, in a single response, and
	// ignored the folder the browser asked for. On a test bucket that is
	// invisible; on HDS-For it is 24,179 objects and 400 GB of metadata behind
	// a 30-second timeout, so the explorer simply never finished - and the
	// folder the user clicked was sent to the *download* route, because the
	// client addressed a listing as `objects/<path>`.
	base := strings.Trim(item.Prefix, "/")
	if base != "" {
		base += "/"
	}
	requested := sanitizeDatasetPrefix(r.URL.Query().Get("prefix"))
	prefix := base + requested

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	objects := []datasetObjectItem{}
	truncated := false
	// errPleinePage termine le listage quand la page est pleine : c'est la fin
	// attendue, pas un echec.
	errPleinePage := errors.New("page complete")
	listErr := store.List(ctx, item.Bucket, objectstore.ListOptions{Prefix: prefix, Recursive: false}, func(obj objectstore.Object) error {
		relPath := obj.Path
		if base != "" && strings.HasPrefix(relPath, base) {
			relPath = strings.TrimPrefix(relPath, base)
		}
		if relPath == "" || relPath == requested {
			return nil
		}
		if len(objects) >= datasetObjectPageSize {
			// Said out loud rather than silently cut: a folder that shows 2,000
			// of its 40,000 files and does not say so is a lie about the data.
			truncated = true
			return errPleinePage
		}
		objects = append(objects, datasetObjectItem{
			Path:         relPath,
			Key:          obj.Path,
			Size:         obj.Size,
			LastModified: obj.LastModified,
			// ContentType n'est pas renseigne, et ne l'etait pas davantage
			// avant : S3 ne le rend pas dans un listing, seulement sur un
			// StatObject. Verifie sur l'instance du 26/11/2026 - le champ
			// etait absent de chaque objet rendu. Garde dans la reponse
			// (omitempty) pour ne pas changer le contrat.
			IsPrefix: strings.HasSuffix(obj.Path, "/"),
		})
		return nil
	})
	if listErr != nil && !errors.Is(listErr, errPleinePage) {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "dataset object listing failed: " + listErr.Error()})
		return
	}
	// La lecture laisse une trace, comme l'ecriture.
	//
	// Quatre-vingt-cinq types d'evenements etaient traces, dont quatorze sur
	// les datasets, et aucun pour le parcours : on pouvait affirmer qu'aucun
	// fichier n'avait ete telecharge, jamais que personne n'avait regarde. Sur
	// de la donnee de sante, les noms de fichiers sont deja de l'information -
	// un dossier patient nomme une personne et ses examens - et c'est la
	// question qu'un promoteur d'etude pose en premier.
	//
	// Le chemin demande et le nombre d'entrees rendues, pas la liste : un
	// journal qui recopie ce qu'il observe devient lui-meme la fuite.
	h.emitAudit(r, identity.UserID(), "dataset.objects.listed", "dataset", item.ID, "",
		"success", "", map[string]any{
			"dataset": item.Name, "classification": item.Classification,
			"prefix": requested, "objects": len(objects), "truncated": truncated,
		})
	writeJSON(w, http.StatusOK, map[string]any{"items": objects, "prefix": requested, "truncated": truncated})
}

// datasetObjectPageSize caps one directory's listing. A folder with more
// entries than this is rare and a browser that tries to render 40,000 rows
// helps nobody.
const datasetObjectPageSize = 2000

// sanitizeDatasetPrefix keeps a request inside the dataset it names: a prefix
// is a folder path under the dataset root, never a way out of it.
func sanitizeDatasetPrefix(raw string) string {
	cleaned := strings.Trim(strings.TrimSpace(raw), "/")
	if cleaned == "" {
		return ""
	}
	for _, segment := range strings.Split(cleaned, "/") {
		if segment == ".." || segment == "." {
			return ""
		}
	}
	return cleaned + "/"
}

func (h Handlers) GetDatasetObject(w http.ResponseWriter, r *http.Request) {
	// The session cookie counts on this route, and only here among the
	// dataset routes.
	//
	// This is the one route a browser fetches without JavaScript in front of
	// it: a <video> or an <img> element goes and gets the bytes itself, and
	// it cannot be given an Authorization header. Asking for one meant the
	// player received 401 and went black - measured on 2026-11-06, on a
	// 375 kB MP4 the server was serving correctly with its content type and
	// its range support.
	//
	// It opens nothing. The cookie is HttpOnly, Secure and SameSite=Lax, so a
	// page on another site embedding this URL sends no cookie at all - Lax
	// withholds it on subresources and keeps it for top-level navigation.
	// What follows is unchanged: the dataset must be readable by this person,
	// a regulated dataset still refuses anything but a previewable root
	// document, the download setting still applies, and the fetch is still
	// audited.
	identity, ok := h.requireIdentityFromSessionOrBearer(w, r)
	if !ok {
		return
	}
	item, found, err := h.datasetStore.GetByID(strings.TrimSpace(r.PathValue("datasetID")))
	if err != nil || !found || !h.canReadDataset(item, identity) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	rel, key := datasetObjectKey(item, r.PathValue("path"))
	if rel == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "object path is required"})
		return
	}
	// Reading one object of a regulated dataset follows the right, not the
	// classification.
	//
	// Stephane, 2026-11-06: "si on a acces au dataset, alors on peut en lire
	// le contenu." Until then a regulated dataset served only a document at
	// its root - a protocol, a README - so somebody holding Read on patient
	// images could list them and open none, and the way to look at a file was
	// to mount it in a workspace, which is a larger grant than the one being
	// avoided.
	//
	// What the classification still forbids is bulk and out-of-band: the ZIP
	// export and the presigned URL remain refused outright for a regulated
	// dataset, a few lines further down each of their routes. One object at a
	// time, to somebody the platform already lets read the dataset, named in
	// the audit line that every fetch writes. That is the difference between
	// reading data and taking a copy of it.
	// This route serves previews as well as saving a file, and the request
	// does not say which. So when downloads are withdrawn it narrows to what
	// the interface can display rather than closing: closing it would take
	// the viewer away too, and nobody asked for a platform you cannot read.
	if h.localDownloadBlocked() && !previewableType(rel) {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "downloading dataset files to a local machine is disabled on this platform",
		})
		return
	}
	store, err := h.datasetObjectStore(item)
	if err != nil || store == nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": datasetS3Error(err)})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	// Stat first, open second. The object is read to decide the content type
	// and to answer a Range, and opening it before knowing threw away a full
	// GET every time a browser asked for a range - which is every time it
	// plays a video.
	info, err := store.Stat(ctx, item.Bucket, key)
	if err != nil {
		h.emitAdvancedAudit(r, identity.UserID(), "dataset.object.download", "dataset", item.ID, "", "failure", "object_not_found", datasetTransferAuditDetails(item, rel, 0))
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset object not found"})
		return
	}
	contentType := info.ContentType
	if contentType == "" {
		lower := strings.ToLower(rel)
		if strings.HasSuffix(lower, ".pdf") {
			contentType = "application/pdf"
		} else if strings.HasSuffix(lower, ".xlsx") {
			contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		} else if strings.HasSuffix(lower, ".ods") {
			contentType = "application/vnd.oasis.opendocument.spreadsheet"
		} else if strings.HasSuffix(lower, ".csv") {
			contentType = "text/csv; charset=utf-8"
		} else if strings.HasSuffix(lower, ".json") {
			contentType = "application/json; charset=utf-8"
		} else if strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".log") || strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml") {
			contentType = "text/plain; charset=utf-8"
		} else if strings.HasSuffix(lower, ".svg") {
			contentType = "image/svg+xml"
		} else if strings.HasSuffix(lower, ".png") {
			contentType = "image/png"
		} else if strings.HasSuffix(lower, ".jpg") || strings.HasSuffix(lower, ".jpeg") {
			contentType = "image/jpeg"
		} else if strings.HasSuffix(lower, ".gif") {
			contentType = "image/gif"
		} else if strings.HasSuffix(lower, ".webp") {
			contentType = "image/webp"
		} else if strings.HasSuffix(lower, ".mp4") || strings.HasSuffix(lower, ".m4v") {
			contentType = "video/mp4"
		} else if strings.HasSuffix(lower, ".webm") {
			contentType = "video/webm"
		} else if strings.HasSuffix(lower, ".ogv") {
			contentType = "video/ogg"
		} else if strings.HasSuffix(lower, ".mov") {
			contentType = "video/quicktime"
		} else {
			contentType = "application/octet-stream"
		}
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `inline; filename="`+strings.ReplaceAll(filepath.Base(rel), `"`, "")+`"`)

	// Partial content, which is what makes a video seekable.
	//
	// This route copied the whole object whatever the request asked for, so a
	// browser could start a film and never jump in it: the <video> element
	// asks for a byte range and, receiving the entire file with a 200, loses
	// the ability to seek and re-downloads from zero. Essilor asked to watch
	// a video from the interface on 2026-11-03; without this the answer would
	// have been a player that plays once, forwards only.
	//
	// Only the first range of a request is served. A multipart range is legal
	// and no browser sends one for media; answering the first is what every
	// static file server does and what the specification allows.
	if start, end, ok := requestedRange(r.Header.Get("Range"), info.Size); ok {
		partial, err := store.GetRange(ctx, item.Bucket, key, start, end-start+1)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "dataset download failed"})
			return
		}
		defer partial.Close()
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, info.Size))
		w.Header().Set("Content-Length", fmt.Sprintf("%d", end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		served, copyErr := io.Copy(w, partial)
		if copyErr != nil {
			h.emitAdvancedAudit(r, identity.UserID(), "dataset.object.download", "dataset", item.ID, "", "failure", "stream_interrupted", datasetTransferAuditDetails(item, rel, served))
			return
		}
		h.emitAdvancedAudit(r, identity.UserID(), "dataset.object.download", "dataset", item.ID, "", "success", "", datasetTransferAuditDetails(item, rel, served))
		return
	}

	obj, err := store.Get(ctx, item.Bucket, key)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "dataset download failed"})
		return
	}
	defer obj.Close()

	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size))
	written, copyErr := io.Copy(w, obj)
	if copyErr != nil {
		h.emitAdvancedAudit(r, identity.UserID(), "dataset.object.download", "dataset", item.ID, "", "failure", "stream_interrupted", datasetTransferAuditDetails(item, rel, written))
		return
	}
	h.emitAdvancedAudit(r, identity.UserID(), "dataset.object.download", "dataset", item.ID, "", "success", "", datasetTransferAuditDetails(item, rel, written))
}

// localDownloadBlocked reports whether this installation withdraws downloads
// to somebody's own machine.
//
// Resolved per request rather than at start-up, like every other setting, so
// an administrator turning it on does not have to wait for a redeployment -
// and so turning it off again is just as quick, which matters when the reason
// was a mistake.
func (h Handlers) localDownloadBlocked() bool {
	if h.settings == nil {
		return false
	}
	return h.settings.String(settings.KeyDatasetLocalDownload) == settings.DatasetDownloadBlocked
}

// previewableType reports whether a file is one the interface can display.
//
// The same list HDS root documents are limited to, without the root-only
// rule. When downloads are withdrawn this is what still comes through the
// object route, because that route serves previews as well: a CSV or a DICOM
// opens in the viewer, an archive does not come out at all.
//
// It bounds casual export, and it is worth being exact about what it does
// not do: a file the interface can display is a file a browser can save.
// Somebody determined keeps what they can already read. The control removes
// the gesture and the bulk routes, which is the difference between a
// platform where data leaves by habit and one where it does not.
func previewableType(relPath string) bool {
	lower := strings.ToLower(strings.Trim(strings.TrimSpace(relPath), "/"))
	for _, suffix := range []string{
		".pdf", ".xlsx", ".ods", ".csv", ".txt", ".json", ".md", ".log",
		".yaml", ".yml", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg",
		// A DICOM is displayed in the interface since the explorer learned to
		// decode one, so it belongs on the list of what an installation that
		// withdraws downloads still shows. The bulk routes do not change: a
		// series still cannot be exported as an archive.
		".dcm",
	} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func (h Handlers) DownloadDatasetObjects(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	item, found, err := h.datasetStore.GetByID(strings.TrimSpace(r.PathValue("datasetID")))
	if err != nil || !found || !h.canReadDataset(item, identity) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	if h.isRegulatedClassification(item.Classification) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "bulk download of a regulated dataset is refused"})
		return
	}
	if h.localDownloadBlocked() {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "downloading dataset files to a local machine is disabled on this platform",
		})
		return
	}
	var req downloadDatasetObjectsRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Paths) == 0 || len(req.Paths) > 100 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "between 1 and 100 paths are required"})
		return
	}
	store, err := h.datasetObjectStore(item)
	if err != nil || store == nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": datasetS3Error(err)})
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+sanitizeK8sName(item.Name)+`-files.zip"`)
	zw := zip.NewWriter(w)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	var downloadedBytes int64
	downloadedObjects := 0
	failedObjects := 0
	for _, requested := range req.Paths {
		rel, key := datasetObjectKey(item, requested)
		if rel == "" {
			continue
		}
		obj, err := store.Get(ctx, item.Bucket, key)
		if err != nil {
			failedObjects++
			continue
		}
		entry, err := zw.Create(rel)
		if err == nil {
			written, copyErr := io.Copy(entry, obj)
			downloadedBytes += written
			if copyErr == nil {
				downloadedObjects++
			} else {
				failedObjects++
			}
		} else {
			failedObjects++
		}
		obj.Close()
	}
	closeErr := zw.Close()
	outcome := "success"
	errorCode := ""
	if failedObjects > 0 || closeErr != nil {
		outcome = "failure"
		errorCode = "zip_partial_failure"
	}
	h.emitAdvancedAudit(r, identity.UserID(), "dataset.objects.download_zip", "dataset", item.ID, "", outcome, errorCode, map[string]any{
		"datasetName":     item.Name,
		"provider":        item.Provider,
		"classification":  item.Classification,
		"requestedCount":  len(req.Paths),
		"downloadedCount": downloadedObjects,
		"failedCount":     failedObjects,
		"bytes":           downloadedBytes,
	})
}

func (h Handlers) CreateDatasetObjectDownloadURL(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	item, found, err := h.datasetStore.GetByID(strings.TrimSpace(r.PathValue("datasetID")))
	if err != nil || !found || !h.canReadDataset(item, identity) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	if h.isRegulatedClassification(item.Classification) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "direct download of a regulated dataset is refused"})
		return
	}
	// The one that matters most: a presigned URL leaves the platform's reach
	// entirely, so it is refused outright rather than narrowed.
	if h.localDownloadBlocked() {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "downloading dataset files to a local machine is disabled on this platform",
		})
		return
	}
	var req downloadDatasetObjectURLRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "object path is required"})
		return
	}
	rel, key := datasetObjectKey(item, req.Path)
	if rel == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "object path is required"})
		return
	}
	store, err := h.datasetObjectStore(item)
	if err != nil || store == nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": datasetS3Error(err)})
		return
	}
	expiry := 15 * time.Minute
	params := url.Values{}
	params.Set("response-content-disposition", `attachment; filename="`+strings.ReplaceAll(filepath.Base(rel), `"`, "")+`"`)
	presignedURL, err := store.PresignedGet(r.Context(), item.Bucket, key, expiry, params)
	if err != nil {
		h.emitAdvancedAudit(r, identity.UserID(), "dataset.object.download_authorize", "dataset", item.ID, "", "failure", "presign_failed", datasetTransferAuditDetails(item, rel, 0))
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to prepare dataset download"})
		return
	}
	details := datasetTransferAuditDetails(item, rel, 0)
	details["expiresInSeconds"] = int(expiry.Seconds())
	h.emitAdvancedAudit(r, identity.UserID(), "dataset.object.download_authorize", "dataset", item.ID, "", "success", "", details)
	writeJSON(w, http.StatusOK, map[string]any{
		"url":       presignedURL.String(),
		"filename":  filepath.Base(rel),
		"expiresAt": time.Now().UTC().Add(expiry),
	})
}

func datasetTransferAuditDetails(item dataset.Dataset, objectPath string, size int64) map[string]any {
	return map[string]any{
		"datasetName":    item.Name,
		"objectPath":     objectPath,
		"provider":       item.Provider,
		"classification": item.Classification,
		"bytes":          size,
	}
}

func (h Handlers) ListDatasetAccess(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	item, found, err := h.datasetStore.GetByID(strings.TrimSpace(r.PathValue("datasetID")))
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "failed to read dataset"})
		return
	}
	if !found || !h.canSeeDataset(item, identity) {
		writeJSON(w, 404, map[string]string{"error": "dataset not found"})
		return
	}
	items, err := h.datasetStore.ListAccess(item.ID)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "failed to list dataset permissions"})
		return
	}
	owner := dataset.Access{DatasetID: item.ID, UserID: item.OwnerID, SubjectType: item.OwnerType, SubjectID: item.OwnerID, Role: "owner", CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt}
	all := append([]dataset.Access{owner}, items...)
	h.nameAccessSubjects(all)
	writeJSON(w, 200, map[string]any{"items": all, "canManage": h.canManageDatasetAccess(item, identity)})
}

func (h Handlers) SetDatasetAccess(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	item, found, err := h.datasetStore.GetByID(strings.TrimSpace(r.PathValue("datasetID")))
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "failed to read dataset"})
		return
	}
	if !found {
		writeJSON(w, 404, map[string]string{"error": "dataset not found"})
		return
	}
	if !h.canManageDatasetAccess(item, identity) {
		writeJSON(w, 403, map[string]string{"error": "dataset owner or global admin required"})
		return
	}
	subjectType := strings.TrimSpace(r.PathValue("subjectType"))
	subjectID := strings.TrimSpace(r.PathValue("subjectID"))
	if subjectType == "" {
		subjectType = "user"
		subjectID = strings.TrimSpace(r.PathValue("userID"))
	}
	var req setDatasetAccessRequest
	if !isGrantableSubjectType(subjectType) || subjectID == "" || json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, 400, map[string]string{"error": "valid subjectType, subjectID, and role are required"})
		return
	}
	req.Role = strings.ToLower(strings.TrimSpace(req.Role))
	if req.Role != "reader" && req.Role != "writer" {
		writeJSON(w, 400, map[string]string{"error": "role must be reader or writer"})
		return
	}
	if subjectType == "organization" {
		organization, found := h.resolveOrganization(subjectID)
		if !found {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no organization named " + subjectID})
			return
		}
		subjectID = organization.ID
	}
	if subjectType == "team" {
		item, found := h.resolveTeam(subjectID)
		if !found {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no team with identifier " + subjectID})
			return
		}
		subjectID = item.ID
	}
	if strings.EqualFold(subjectType, item.OwnerType) && strings.EqualFold(subjectID, item.OwnerID) {
		writeJSON(w, 400, map[string]string{"error": "owner role cannot be changed"})
		return
	}
	now := time.Now().UTC()
	access := dataset.Access{DatasetID: item.ID, UserID: subjectID, SubjectType: subjectType, SubjectID: subjectID, Role: req.Role, CreatedAt: now, UpdatedAt: now}
	if existing, exists, _ := h.datasetStore.GetAccess(item.ID, subjectType, subjectID); exists {
		access.CreatedAt = existing.CreatedAt
	}
	if err := h.datasetStore.SetAccess(access); err != nil {
		writeJSON(w, 500, map[string]string{"error": "failed to set dataset permission"})
		return
	}
	// Who may see this, decided by whom, and when.
	//
	// The trail recorded uploads and downloads and not this, which is the
	// wrong half. Reading an object is the consequence; granting the access is
	// the decision, and it is the decision a data protection officer asks
	// about first - "who could see this dataset, since when, and who said so".
	// On 2026-09-21 an entire organisation was found holding read access to a
	// health dataset and nobody could say who had given it, because nothing
	// had been written down. The classification travels with the entry so a
	// regulated dataset can be filtered out of a year of activity without
	// joining anything.
	h.emitAudit(r, identity.UserID(), "dataset.access.grant", "dataset", item.ID, "", "success", "",
		map[string]any{
			"dataset": item.Name, "classification": item.Classification,
			"subjectType": subjectType, "subjectId": subjectID, "role": req.Role,
		})
	writeJSON(w, 200, access)
}

func (h Handlers) DeleteDatasetAccess(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	item, found, err := h.datasetStore.GetByID(strings.TrimSpace(r.PathValue("datasetID")))
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "failed to read dataset"})
		return
	}
	if !found {
		writeJSON(w, 404, map[string]string{"error": "dataset not found"})
		return
	}
	if !h.canManageDatasetAccess(item, identity) {
		writeJSON(w, 403, map[string]string{"error": "dataset owner or global admin required"})
		return
	}
	// Le meme sujet que l'octroi, resolu de la meme facon.
	//
	// Cette ligne lisait le chemin brut : revoquer un octroi accorde a
	// "essilor" - l'alias, qui est ce que l'ecran affiche - ne supprimait
	// rien et repondait 204. On croyait avoir retire un acces.
	subjectType, subjectID, status, probleme := h.grantSubject(r)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": probleme})
		return
	}
	if strings.EqualFold(subjectType, item.OwnerType) && strings.EqualFold(subjectID, item.OwnerID) {
		writeJSON(w, 400, map[string]string{"error": "owner permission cannot be removed"})
		return
	}
	if err := h.datasetStore.DeleteAccess(item.ID, subjectType, subjectID); err != nil {
		writeJSON(w, 500, map[string]string{"error": "failed to delete dataset permission"})
		return
	}
	// A withdrawal is as much of a decision as a grant, and the pair is what
	// makes a period answerable: without it, a dataset nobody can reach today
	// says nothing about who could reach it last month.
	h.emitAudit(r, identity.UserID(), "dataset.access.revoke", "dataset", item.ID, "", "success", "",
		map[string]any{
			"dataset": item.Name, "classification": item.Classification,
			"subjectType": subjectType, "subjectId": subjectID,
		})
	w.WriteHeader(http.StatusNoContent)
}

func (h Handlers) UpdateDatasetOwner(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	item, found, err := h.datasetStore.GetByID(strings.TrimSpace(r.PathValue("datasetID")))
	if err != nil || !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	if !h.canManageDatasetAccess(item, identity) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "dataset owner or global admin required"})
		return
	}
	var req setDatasetOwnerRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid ownerType and ownerId are required"})
		return
	}
	ownerType, ownerID, status, probleme := h.normaliseOwner(req.OwnerType, req.OwnerID, identity)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": probleme})
		return
	}
	req.OwnerType, req.OwnerID = ownerType, ownerID
	// Regulated data belongs to an organization, never to a person.
	//
	// Both were accepted, and the difference was discovered the hard way: a
	// health dataset owned by Essilor was handed to one of its members, who
	// was trying to unblock herself. It did not unblock her - attaching
	// regulated data to a project is a global administrator's decision, which
	// ownership does not confer - and it removed the access every other member
	// of that organization held through it. One well-meant action, two
	// colleagues cut off, and nothing in the way.
	//
	// The day the named person leaves, an organization's health data has an
	// owner who no longer exists. That alone settles it.
	if !ownerAllowedForClassification(h.classifications(), item.Classification, req.OwnerType) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": regulatedOwnerError})
		return
	}
	if err := h.datasetStore.UpdateOwner(item.ID, req.OwnerType, req.OwnerID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to update dataset owner"})
		return
	}
	previousType, previousID := firstNonEmpty(item.OwnerType, "user"), firstNonEmpty(item.OwnerID, item.OwnerUserID)
	h.settleOwnership(previousType, previousID, req.OwnerType, req.OwnerID, "writer", h.datasetGrantWriter(item.ID))
	h.emitAdvancedAudit(r, identity.UserID(), "dataset.owner.transfer", "dataset", item.ID, "", "success", "", map[string]any{"previousOwnerType": item.OwnerType, "previousOwnerId": item.OwnerID, "ownerType": req.OwnerType, "ownerId": req.OwnerID})
	updated, _, _ := h.datasetStore.GetByID(item.ID)
	writeJSON(w, http.StatusOK, updated)
}

const regulatedOwnerError = "a health dataset belongs to an organization, not to a person"

// ownerAllowedForClassification reports whether this kind of owner may hold
// this kind of data.
//
// Regulated data belongs to an organization, never to a person. Both were
// accepted, and the difference was learned from a real one: a health dataset
// owned by Essilor was handed to one of its members who was trying to unblock
// herself. It did not unblock her - attaching regulated data to a project is a
// global administrator's decision, which ownership does not confer - and it
// removed the access every other member of that organization held through it.
// One well-meant action, two colleagues cut off, nothing in the way.
//
// The day the named person leaves, an organization's health data has an owner
// who no longer exists. That alone settles it.
func ownerAllowedForClassification(levels classificationpkg.Set, level, ownerType string) bool {
	if !levels.IsRegulated(level) {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(ownerType), "organization")
}

func (h Handlers) organizationExists(organizationID string) bool {
	_, found := h.resolveOrganization(organizationID)
	return found
}

// resolveOrganization accepts whichever handle the caller has - the
// identifier or the alias - and answers with the organization itself.
//
// Keycloak gives an organization both, and the interface offers the alias
// because that is what a person recognises: "imt", not
// 57c801a4-f273-4844-97c6-28307872a480. Every check here compared against the
// identifier alone, so transferring a project to an organization that plainly
// exists was refused with "organization does not exist" - the platform telling
// somebody their own organization is imaginary.
//
// Callers use the resolved ID from here on, so what gets stored is always the
// identifier, whatever the caller typed.
// callerTeamIDs is every team the caller belongs to.
//
// Matched on both the username and the email, for the reason the account list
// already records: a team is composed from whichever identifier the
// administrator had in front of them, and a directory that answers
// "Malinet.C" to a store holding "malinetc" produces an access list where
// half the grants silently do not apply.
// teamIDsForUser is the same answer for the places that only carry a user
// identifier - project authorisation, which predates the catalogue's subjects.
func (h Handlers) teamIDsForUser(userID string) []string {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil
	}
	return h.callerTeamIDs(auth.Identity{Username: userID, Subject: userID})
}

func (h Handlers) callerTeamIDs(identity auth.Identity) []string {
	if h.teamStore == nil {
		return nil
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, identifier := range []string{identity.Username, identity.Email, identity.Subject} {
		identifier = strings.TrimSpace(identifier)
		if identifier == "" {
			continue
		}
		items, err := h.teamStore.ListByUser(identifier)
		if err != nil {
			// Degraded rather than denied: a team store that cannot answer
			// must not turn every grant into a refusal.
			log.Printf("access: teams unavailable for %s: %v", identifier, err)
			continue
		}
		for _, item := range items {
			if !seen[item.ID] {
				seen[item.ID] = true
				ids = append(ids, item.ID)
			}
		}
	}
	return ids
}

// resolveTeam accepts a team identifier and answers whether it names one.
//
// By identifier only, never by name: two organizations may each have a team
// called "imagerie", and a grant that resolved a name would hand one
// organization's project to the other one's people.
// resolveTeam accepts an identifier or a name.
//
// A name because that is what somebody types, an identifier because that is
// what a screen already holds. The identifier wins: team names are not unique
// across organizations, so a name that matches two teams is refused rather
// than guessed - picking one would hand somebody's data to the wrong group
// without saying so.
func (h Handlers) resolveTeam(identifier string) (team.Team, bool) {
	identifier = strings.TrimSpace(identifier)
	if h.teamStore == nil || identifier == "" {
		return team.Team{}, false
	}
	if item, found, err := h.teamStore.GetByID(identifier); err == nil && found {
		return item, true
	}
	matches := []team.Team{}
	for _, organizationID := range h.allOrganizationIDs() {
		items, err := h.teamStore.ListByOrganization(organizationID)
		if err != nil {
			continue
		}
		for _, item := range items {
			if strings.EqualFold(strings.TrimSpace(item.Name), identifier) {
				matches = append(matches, item)
			}
		}
	}
	if len(matches) == 1 {
		return matches[0], true
	}
	return team.Team{}, false
}

func (h Handlers) resolveOrganization(identifier string) (keycloak.Organization, bool) {
	identifier = strings.TrimSpace(identifier)
	if h.keycloak == nil || identifier == "" {
		return keycloak.Organization{}, false
	}
	organizations, err := h.keycloak.ListOrganizations()
	if err != nil {
		return keycloak.Organization{}, false
	}
	for _, organization := range organizations {
		if !organization.Enabled {
			continue
		}
		if organization.ID == identifier || strings.EqualFold(organization.Alias, identifier) {
			return organization, true
		}
	}
	return keycloak.Organization{}, false
}

// datasetObjectsFollowTheRegistration says whether removing this dataset's
// registration also destroys what it holds.
//
// Only for a bucket the platform created itself, and never for regulated data.
// The provider is the weak half of that test: dataset.New defaults it to
// "minio" when a caller names none, so an external bucket registered by a
// script or by a form with the field left empty reads as local. The
// classification is the half that cannot be defaulted into the wrong answer.
func datasetObjectsFollowTheRegistration(levels classificationpkg.Set, item dataset.Dataset) bool {
	return !levels.IsRegulated(item.Classification) &&
		item.Provider == "minio" &&
		strings.TrimSpace(item.Bucket) != ""
}

func (h Handlers) DeleteDataset(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	datasetID := strings.TrimSpace(r.PathValue("datasetID"))
	if datasetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "datasetID is required"})
		return
	}
	item, found, err := h.datasetStore.GetByID(datasetID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read dataset"})
		return
	}
	// Supprimer releve de l'administration, comme renommer et transferer.
	// Cette ligne lisait le role "donnee", si bien qu'un dataset possede par
	// une organisation n'etait plus supprimable par personne - alors que
	// l'ecran de ses administrateurs leur propose toujours le bouton.
	if !found || !h.canAdministerDataset(item, identity) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	if h.isRegulatedClassification(item.Classification) && !h.isGlobalAdmin(identity) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "global admin role required to delete a regulated dataset"})
		return
	}
	if h.runtime != nil && strings.TrimSpace(item.Bucket) != "" {
		volumeName := "dataset-" + sanitizeK8sName(item.ID)
		if err := h.runtime.DeleteS3Volume(volumeName); err != nil && !isNotFoundError(err) {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to delete direct S3 dataset mount: " + err.Error()})
			return
		}
	}
	// Regulated data is never destroyed by removing its registration.
	//
	// The branch below empties the bucket and then removes it, and it is
	// guarded by a provider string that defaults to "minio" whenever the
	// caller named none - dataset.New does that, deliberately, for the
	// platform's own buckets. So a regulated bucket registered without a
	// provider, by a script or by a form that left the field empty, would be
	// marked local and deleting the registration would delete the patients'
	// files. Nothing about the classification was consulted.
	//
	// Measured on 2026-10-12 before withdrawing HDS access from the sandbox
	// installation: the three HDS datasets there carried "s3" and
	// "clever-cloud", so the branch would not have fired. That is luck, not
	// design, and the operation about to be performed is exactly the one this
	// would have turned into a disaster.
	//
	// So the two acts are separated. Withdrawing a dataset is a decision about
	// access; destroying what it holds is a decision about data, and the
	// second never rides along with the first. A platform-hosted bucket that
	// genuinely has to go is emptied through the object routes, by somebody
	// who typed that intent.
	if h.isRegulatedClassification(item.Classification) && item.Provider == "minio" && h.minioClient != nil {
		log.Printf("dataset %s (%s) deregistered; its bucket %q was kept: an HDS dataset's objects are never removed with its registration",
			item.ID, item.Name, item.Bucket)
	}
	// Named here rather than tested inline, because the audit below has to
	// say whether the files went with the registration: those are two
	// different events for whoever reads the trail afterwards.
	objectsDestroyed := datasetObjectsFollowTheRegistration(h.classifications(), item) && h.minioClient != nil
	if objectsDestroyed {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		store := objectstore.NewS3(h.minioClient, h.minioRegion)
		keys := []string{}
		if err := store.List(ctx, item.Bucket, objectstore.ListOptions{Recursive: true},
			func(object objectstore.Object) error {
				keys = append(keys, object.Path)
				return nil
			}); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to list local dataset objects: " + err.Error()})
			return
		}
		if err := store.RemoveAll(ctx, item.Bucket, keys); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to delete local dataset objects: " + err.Error()})
			return
		}
		if err := store.RemoveBucket(ctx, item.Bucket); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to delete local dataset bucket: " + err.Error()})
			return
		}
	}
	// What was read from this dataset goes with it.
	//
	// An ontology is a reading of a source and an extract is a selection
	// inside that reading; neither means anything once the source is gone.
	// They used to stay: withdrawing the three HDS datasets from the sandbox
	// on 2026-10-19 left `PREMYOM1000` pointing at a dataset that no longer
	// existed and `anterion-3-sujets` naming three subjects, both reachable
	// from no screen. Access had been withdrawn everywhere except in the two
	// rows that said which patients had been selected.
	//
	// Removed before the dataset rather than after: if this fails, derived
	// views of a dataset that still exists are missing, and a rescan rebuilds
	// them. The other order leaves exactly the orphans this repairs.
	removedReadings, err := h.deleteDatasetReadings(datasetID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete what was read from this dataset: " + err.Error()})
		return
	}
	if removedReadings > 0 {
		log.Printf("dataset %s (%s): %d ontology/extract row(s) read from it were removed with it", item.ID, item.Name, removedReadings)
	}
	if err := h.datasetStore.Delete(datasetID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete dataset"})
		return
	}
	if item.CredentialName != "" {
		credentialUserID := item.CredentialUserID
		if credentialUserID == "" {
			credentialUserID = item.OwnerUserID
		}
		_ = h.secretStore.Delete(credentialUserID, item.CredentialName)
	}
	// Withdrawing a dataset is the most consequential act available on this
	// screen, and it was the one the trail could not name: the generic
	// "api.mutation.delete" line said a DELETE had returned 204 on a path,
	// while removing a single one of that dataset's files was recorded as
	// "dataset.objects.deleted". The two facts an auditor needs afterwards
	// are what was withdrawn and whether its contents went with it.
	h.emitAudit(r, identity.UserID(), "dataset.delete", "dataset", item.ID, "", "success", "", map[string]any{
		"name":             item.Name,
		"classification":   item.Classification,
		"provider":         item.Provider,
		"objectsDestroyed": objectsDestroyed,
		"readingsRemoved":  removedReadings,
	})
	w.WriteHeader(http.StatusNoContent)
}

// deleteDatasetReadings removes the ontologies scanned from this dataset and
// the extracts cut from them, and says how many rows went. The files they
// listed are never touched: these rows are readings, not data.
func (h Handlers) deleteDatasetReadings(datasetID string) (int, error) {
	if h.ontologyStore == nil {
		return 0, nil
	}
	ontologies, err := h.ontologyStore.ListAll()
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, item := range ontologies {
		if item.SourceType != "dataset" || item.SourceID != datasetID {
			continue
		}
		if h.extractStore != nil {
			extracts, err := h.extractStore.ListByOntology(item.ID)
			if err != nil {
				return removed, err
			}
			for _, selection := range extracts {
				if err := h.extractStore.Delete(selection.ID); err != nil {
					return removed, err
				}
				removed++
			}
		}
		if err := h.ontologyStore.Delete(item.ID); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

func (h Handlers) ListProjectDatasets(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	userID := identity.UserID()
	projectID := strings.TrimSpace(r.PathValue("projectID"))
	if projectID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "projectID is required"})
		return
	}
	if !h.requireProjectMember(w, projectID, userID, "dataset listing") {
		return
	}
	ids, err := h.projectResourceStore.ListProjectDatasetIDs(projectID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list project datasets"})
		return
	}
	items := make([]dataset.Dataset, 0, len(ids))
	for _, id := range ids {
		item, found, err := h.datasetStore.GetByID(id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load project dataset"})
			return
		}
		// Ce que cette personne peut lire ou administrer.
		//
		// La liste rendait le bucket, le prefixe, l'endpoint et la
		// classification de chaque dataset attache a tout membre du projet,
		// alors que le montage dans le workspace demande, lui, le droit de
		// lecture : on nommait une donnee que la personne n'ouvrirait
		// jamais, avec ou se la procurer.
		if found && h.canSeeDataset(item, identity) {
			items = append(items, item)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h Handlers) AttachProjectDataset(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	projectID := strings.TrimSpace(r.PathValue("projectID"))
	datasetID := strings.TrimSpace(r.PathValue("datasetID"))
	if projectID == "" || datasetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "projectID and datasetID are required"})
		return
	}
	if !h.requireProjectRole(w, projectID, identity.UserID(), actionAttachDataset, "dataset attach") {
		return
	}
	item, found, err := h.datasetStore.GetByID(datasetID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read dataset"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	// La matrice decide, comme pour un extrait tire de la meme donnee.
	//
	// Cette ligne appliquait une regle ecrite en dur : administrer
	// l'organisation proprietaire, et administrer le projet. Une equipe a qui
	// le dataset etait partage ne pouvait donc rien monter, et la case
	// « Rattacher une donnee reglementee a un projet », cochee sur une ligne
	// de role, ne changeait rien - elle ne gouvernait que les extraits. Deux
	// regles pour le meme acte, livrer des octets reglementes a une charge de
	// travail, dont une seule etait visible a l'ecran.
	//
	// Stephane, 2026-11-06 : « il faut remettre le droit dans la matrice et
	// arreter de coder des trucs en dur. »
	if h.isRegulatedClassification(item.Classification) && !h.requireCapability(w, identity, platformrole.AttachRegulatedData) {
		return
	}
	if !h.canAssignDataset(identity, item, projectID) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": h.datasetAssignmentError(item)})
		return
	}
	// Et l'inverse : une application deja servie publiquement interdit
	// d'attacher de la donnee reglementee a ce projet.
	if h.isRegulatedClassification(item.Classification) {
		if nom := h.projectServesPubliclyNamed(projectID); nom != "" {
			writeJSON(w, http.StatusConflict, map[string]string{
				"error": "this project publishes an application to the public (" + nom + "): regulated data cannot be attached to it",
			})
			return
		}
	}
	if exists, err := h.projectExists(projectID); err != nil || !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "project not found"})
		return
	}
	if err := h.projectResourceStore.AttachDataset(projectID, datasetID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to attach dataset"})
		return
	}
	// Attaching data to a project is what makes it readable inside a
	// workspace, and attaching regulated data is the act the capability
	// matrix has a line of its own for. The classification is recorded with
	// it so the trail can be read for that question alone.
	h.emitAudit(r, identity.UserID(), "dataset.attached", "dataset", item.ID, projectID, "success", "", map[string]any{
		"name":           item.Name,
		"classification": item.Classification,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (h Handlers) DetachProjectDataset(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	projectID := strings.TrimSpace(r.PathValue("projectID"))
	datasetID := strings.TrimSpace(r.PathValue("datasetID"))
	if projectID == "" || datasetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "projectID and datasetID are required"})
		return
	}
	if !h.requireProjectRole(w, projectID, identity.UserID(), actionAttachDataset, "dataset detach") {
		return
	}
	if _, found, err := h.datasetStore.GetByID(datasetID); err != nil || !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "dataset not found"})
		return
	}
	// Detacher ne demande qu'a administrer le projet.
	//
	// La meme autorisation que pour attacher gardait cette ligne, et elle
	// fabriquait un etat bloque : on revoque la lecture d'un dataset, plus
	// personne ne peut le retirer du projet, et le filler continue de le
	// monter dans les workspaces. Retirer une donnee d'un projet ne divulgue
	// rien ; c'est l'inverse. Les extraits et les connecteurs se detachent
	// deja comme cela.
	if err := h.projectResourceStore.DetachDataset(projectID, datasetID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to detach dataset"})
		return
	}
	h.emitAudit(r, identity.UserID(), "dataset.detached", "dataset", datasetID, projectID, "success", "", nil)
	w.WriteHeader(http.StatusNoContent)
}

func (h Handlers) canAssignDataset(identity auth.Identity, item dataset.Dataset, projectID string) bool {
	if !h.datasetAvailableInEdition(item) {
		return false
	}
	if h.isGlobalAdmin(identity) {
		return true
	}
	// La donnee reglementee n'a plus de branche ici : la fonction de la
	// matrice est verifiee par le handler, qui sait dire laquelle manque.
	// Ce qui reste est commun aux deux classifications.
	//
	// Lire ou administrer : les deux donnent le droit d'attacher.
	//
	// Seul le proprietaire pouvait attacher, donc une equipe a qui on avait
	// accorde la lecture devait demander a quelqu'un d'autre de monter la
	// donnee dans son propre projet. C'est la meme queue que la regle HDS
	// au-dessus a defaite, pour la meme raison : le garde-fou est le role de
	// projet, verifie par le handler avant d'arriver ici.
	return h.canSeeDataset(item, identity)
}

// administersProject is project administration as the platform decides it:
// the owner, or a role that resolves to administrator. A custom role answers
// through the built-in it is based on, like everywhere else.
func (h Handlers) administersProject(projectID, userID string) bool {
	if item, found, err := h.projectByID(projectID); err == nil && found && h.projectOwnedBy(item, userID) {
		return true
	}
	role, ok := h.effectiveProjectRole(projectID, userID)
	return ok && h.baseRole(role) == access.RoleAdmin
}

// datasetAssignmentError says which of the two refusals actually happened.
//
// It used to answer "requires Enterprise Edition" for every HDS refusal, which
// is true only on Community. On an Enterprise installation the edition is
// present and the real reason is the rule below it: attaching regulated data to
// a project is a global admin's decision. A member reading the old message was
// told their platform lacked a licence it holds, went looking for the wrong
// thing, and had no way to learn that the person who could help was their own
// administrator.
//
// Registration a few hundred lines above already separates these two cases.
// This is the same separation, in the place that was still collapsing them.
func (h Handlers) datasetAssignmentError(item dataset.Dataset) string {
	if !h.datasetAvailableInEdition(item) {
		return "HDS dataset management requires NoryxLab Enterprise Edition"
	}
	return "dataset owner or global admin role required to assign this dataset"
}

// datasetObjectStore is what every read of a dataset should go through.
//
// The same resolution as datasetS3Client - the dataset's own endpoint and its
// own credential - behind the interface in internal/objectstore, so a handler
// does not name minio-go and a test does not need an S3 endpoint.
func (h Handlers) datasetObjectStore(item dataset.Dataset) (objectstore.Store, error) {
	if h.datasetStores != nil {
		return h.datasetStores(item)
	}
	client, region, err := h.datasetS3Client(item)
	if err != nil {
		return nil, err
	}
	return objectstore.NewS3(client, region), nil
}

func (h Handlers) datasetS3Client(item dataset.Dataset) (*minio.Client, string, error) {
	if !h.datasetAvailableInEdition(item) {
		return nil, "", errors.New("HDS dataset management requires NoryxLab Enterprise Edition")
	}
	if item.Provider == "minio" {
		if h.isRegulatedClassification(item.Classification) {
			return nil, "", errors.New("HDS datasets cannot use the internal MinIO profile")
		}
		return h.minioClient, h.minioRegion, nil
	}
	if item.CredentialName != "" {
		credentialUserID := item.CredentialUserID
		if credentialUserID == "" {
			credentialUserID = item.OwnerUserID
		}
		credentialItem, found, err := h.secretStore.GetByName(credentialUserID, item.CredentialName)
		if err != nil {
			return nil, "", errors.New("failed to read dataset S3 credentials")
		}
		if !found {
			return nil, "", errors.New("dataset S3 credentials are missing")
		}
		decrypted, err := security.DecryptString(h.secretsMasterKey, credentialItem.ValueEncrypted)
		if err != nil {
			return nil, "", errors.New("failed to decrypt dataset S3 credentials")
		}
		var credential datasetS3Credential
		if err := json.Unmarshal([]byte(decrypted), &credential); err != nil {
			return nil, "", errors.New("invalid dataset S3 credentials")
		}
		client, err := newDedicatedDatasetS3Client(item.Endpoint, item.Region, credential.AccessKey, credential.SecretKey)
		return client, item.Region, err
	}
	return nil, "", errors.New("dataset-dedicated S3 credentials are not configured")
}

func newDedicatedDatasetS3Client(endpoint, region, accessKey, secretKey string) (*minio.Client, error) {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, errors.New("external S3 endpoint must be a valid HTTPS URL")
	}
	return minio.New(parsed.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(strings.TrimSpace(accessKey), strings.TrimSpace(secretKey), ""),
		Secure: true,
		Region: strings.TrimSpace(region),
	})
}

func datasetS3Error(err error) string {
	if err != nil {
		return err.Error()
	}
	return "object storage service profile is not configured"
}

// callerOrganizationIDs is where this person works, as the directory says.
//
// A fact, not a permission. It is read by exactly one thing - whether an
// explicit grant made to an organization reaches them - and by nothing else.
func (h Handlers) callerOrganizationIDs(identity auth.Identity) []string {
	if h.keycloak == nil {
		return nil
	}
	organizations, err := h.keycloak.ListUserOrganizations(directoryIdentifier(identity))
	if err != nil {
		// Degraded rather than denied, as everywhere else on this path: a
		// directory that cannot answer must not turn every grant into a
		// refusal.
		log.Printf("access: organizations unavailable for %s: %v", identity.UserID(), err)
		return nil
	}
	ids := make([]string, 0, len(organizations))
	for _, organization := range organizations {
		if organization.Enabled {
			ids = append(ids, organization.ID)
		}
	}
	return ids
}

// administeredOrganizationIDs is which organizations named this person, or one
// of their teams, an administrator.
//
// Fails closed in both directions that matter. No store means nobody
// administers by organization, which is how an installation behaves before it
// names anybody; a store that cannot answer returns nothing rather than
// guessing, because the guess that was being made - "a member administers" -
// is the one that gave a newcomer the power to delete health data.
func (h Handlers) administeredOrganizationIDs(identity auth.Identity) []string {
	if h.organizationStore == nil {
		return nil
	}
	ids, err := h.organizationStore.AdministeredBy(
		identityIdentifiers(identity), h.callerTeamIDs(identity))
	if err != nil {
		log.Printf("access: organization administrators unavailable for %s: %v", identity.UserID(), err)
		return nil
	}
	return ids
}

// identityIdentifiers is every name this person answers to, because an
// administrator naming them typed one of three: the username, the e-mail, or
// the directory's subject id.
func identityIdentifiers(identity auth.Identity) []string {
	return []string{
		strings.TrimSpace(identity.Username),
		strings.TrimSpace(identity.Email),
		strings.TrimSpace(identity.Subject),
		strings.TrimSpace(identity.UserID()),
	}
}

// datasetGrantWriter is the dataset's access list as the settlement needs it.
func (h Handlers) datasetGrantWriter(datasetID string) grantWriter {
	return func(subjectType, subjectID, role string) error {
		now := time.Now().UTC()
		return h.datasetStore.SetAccess(dataset.Access{DatasetID: datasetID, SubjectType: subjectType, SubjectID: subjectID, Role: role, CreatedAt: now, UpdatedAt: now})
	}
}
