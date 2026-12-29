package handlers

import (
	"encoding/json"
	"fmt"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/classification"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/platformrole"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/auth"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/project"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/workspace"
	noryxruntime "github.com/Noryxlab/NoryxLab-CE/backend/internal/runtime"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/security"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/workspacekind"
)

type createWorkspaceRequest struct {
	ProjectID    string `json:"projectId"`
	Name         string `json:"name"`
	IDE          string `json:"ide"`
	Image        string `json:"image"`
	StorageSize  string `json:"storageSize"`
	HardwareTier string `json:"hardwareTier"`
}

var (
	workspaceStorageSizePattern = regexp.MustCompile(`^([1-9][0-9]*)([A-Za-z]+)$`)
	workspaceStorageUnits       = map[string]string{
		"mi": "Mi",
		"gi": "Gi",
		"ti": "Ti",
		"m":  "M",
		"g":  "G",
		"t":  "T",
	}
	allowedWorkspaceIDEs = map[string]bool{
		"jupyter": true,
		"vscode":  true,
		"rstudio": true,
	}
)

const (
	workspaceProjectMountPath  = "/mnt"
	workspaceRequirementsFile  = "/mnt/requirements.txt"
	workspaceProjectVenvPath   = "/mnt/.venv"
	workspaceReposPath         = "/repos"
	workspaceDatasetsPath      = "/datasets"
	workspaceVSCodeFilePath    = "/home/noryx/.noryx-profile/vscode/noryx.code-workspace"
	defaultWorkspaceProfileDir = "/home/noryx/.noryx-profile"
)

type workspaceAttachedRepo struct {
	Name string
	URL  string
	// AuthSecretName names the credential, where AuthEnvName names the
	// variable the workload reads it through. The provenance resolver needs
	// the secret itself: a private forge answers 401 to an anonymous ref
	// discovery, and every repository attached here is private.
	AuthSecretName string
	AuthEnvName    string
	DefaultRef     string
	GitAuthorName  string
	GitAuthorEmail string
}

type workspaceAttachedDataset struct {
	ID        string
	Name      string
	Bucket    string
	Prefix    string
	Endpoint  string
	AccessKey string
	SecretKey string
	UseSSL    bool
	ReadOnly  bool
	// ReadOnlyReason says why the mount is read-only when the person's own
	// right was not the cause. Empty means the right decided, which is the
	// ordinary case and needs no explanation.
	ReadOnlyReason string
	// Classification carries the dataset's own level - whatever word the
	// installation declared for it - so a decision about what may touch it
	// can be taken where the workspace is assembled rather than inferred
	// from a bucket name.
	Classification string
}

// isRegulated reports whether this dataset carries a level the installation
// has declared regulated.
//
// It used to compare to the literal "hds", which made every rule in the
// platform a rule about health data. The apparatus was never that: it is
// about a boundary an installation decided to hold, and health was the first
// one we were asked for. ADR-061.
//
// The set comes from the caller because this type is assembled before the
// handlers are reachable; passing it in keeps the decision in one place
// instead of handing this struct a database.
func (d workspaceAttachedDataset) isRegulated(levels classification.Set) bool {
	return levels.IsRegulated(d.Classification)
}

// anyRegulatedDataset answers the question the assistant has to be refused on.
func anyRegulatedDataset(levels classification.Set, datasets []workspaceAttachedDataset) bool {
	for _, dataset := range datasets {
		if dataset.isRegulated(levels) {
			return true
		}
	}
	return false
}

func (h Handlers) ListWorkspaces(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.requireUserID(w, r)
	if !ok {
		return
	}

	// Keep API/UI idempotent after back restarts: rebuild missing workspace records
	// from running Kubernetes pods labeled as noryx workspaces.
	h.syncWorkspacesFromRuntime(userID)

	items, err := h.workspaceStore.List()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list workspaces"})
		return
	}

	// The same filter every other family applies. Without it a project's
	// workspace screen listed every workspace the caller could see anywhere:
	// the interface asked for one project, the API answered with all of them,
	// and a brand-new project opened showing somebody else's work.
	projectFilter := strings.TrimSpace(r.URL.Query().Get("projectId"))
	filtered := make([]workspace.Workspace, 0, len(items))
	readiness, hasReadiness := h.runtime.(noryxruntime.WorkspaceReadiness)
	for _, item := range items {
		if projectFilter != "" && item.ProjectID != projectFilter {
			continue
		}
		if !h.hasProjectMembership(userID, item.ProjectID) {
			continue
		}
		// Readiness refines a live workspace; it does not overrule a dead one.
		//
		// The sync above reads the pod's phase and writes "failed" when the
		// kernel has killed it. This block then assigned running or launching
		// unconditionally, so "failed" could never reach the screen: a
		// workspace killed for memory came back as running because its Service
		// still existed, and its owner clicked it and got a proxy error from a
		// card that had just said it was fine. The comment inside
		// syncWorkspacesFromRuntime describes exactly this bug; that fix
		// stopped at the sync and did not notice the line undoing it.
		//
		// A terminal status is a fact about the pod. Endpoints say whether
		// traffic can reach it, which is a different question and not one that
		// can bring it back.
		if hasReadiness && item.ServiceName != "" && !isTerminalWorkspaceStatus(item.Status) {
			ready, err := readiness.IsServiceReady(item.ServiceName)
			if err == nil {
				if ready {
					item.Status = "running"
				} else {
					item.Status = "launching"
				}
			} else if isNotFoundError(err) {
				// Runtime service no longer exists: cleanup stale DB record.
				_ = h.workspaceStore.Delete(item.ID)
				continue
			}
		}
		filtered = append(filtered, item)
	}

	writeJSON(w, http.StatusOK, map[string]any{"items": filtered})
}

func (h Handlers) syncWorkspacesFromRuntime(_ string) {
	discovery, ok := h.runtime.(noryxruntime.WorkspaceDiscovery)
	if !ok {
		return
	}
	runtimeItems, err := discovery.ListWorkspaces()
	if err != nil {
		// Said out loud, because the consequence is a screen that looks fine.
		//
		// Every workspace record is rebuilt from this listing: its phase, its
		// limits, when it started. When the call fails the function returned
		// here without a word, and the list endpoint then served whatever was
		// last written - a workspace that died an hour ago still described as
		// running, with the figures it had when it was. Nothing on the screen
		// distinguishes that from a screen that is up to date, and nothing in
		// the logs distinguished it either.
		log.Printf("workspaces: the runtime listing failed, records are being served stale: %v", err)
		return
	}
	vus := make(map[string]struct{}, len(runtimeItems))
	for _, item := range runtimeItems {
		if strings.TrimSpace(item.WorkspaceID) == "" || strings.TrimSpace(item.ProjectID) == "" {
			continue
		}
		vus[item.WorkspaceID] = struct{}{}
		h.ensureProjectInStore(item.ProjectID)
		existingRecord, found, err := h.workspaceStore.GetByID(item.WorkspaceID)
		if err != nil {
			continue
		}

		if strings.TrimSpace(item.Kind) == "" && found {
			item.Kind = existingRecord.Kind
		}
		if strings.TrimSpace(item.AccessToken) == "" && found {
			item.AccessToken = existingRecord.AccessToken
		}
		// Le lanceur, que le pod ne porte pas : une etiquette Kubernetes
		// n'accepte ni "@" ni certaines formes d'identifiant, et un workspace
		// est lance par une personne dont le nom en contient. Il se conserve
		// donc depuis la ligne existante ; une ligne perdue retombe sur le
		// role de projet, comme avant ce champ.
		lanceur := ""
		if found {
			lanceur = existingRecord.OwnerUserID
		}

		recordName := item.PodName
		if found && strings.TrimSpace(existingRecord.Name) != "" {
			recordName = existingRecord.Name
		}

		if found {
			_ = h.workspaceStore.Delete(item.WorkspaceID)
		}
		kind := normalizeWorkspaceKind(item.Kind)
		accessURL := workspaceAccessURL(kind, item.WorkspaceID)
		createdAt := item.CreatedAt
		if createdAt.IsZero() && found {
			createdAt = existingRecord.CreatedAt
		}
		if createdAt.IsZero() {
			createdAt = time.Now().UTC()
		}

		record := workspace.Workspace{
			ID:           item.WorkspaceID,
			ProjectID:    item.ProjectID,
			Kind:         kind,
			Name:         recordName,
			Image:        item.Image,
			PodName:      item.PodName,
			ServiceName:  item.ServiceName,
			PVCName:      "project-" + sanitizeK8sName(item.ProjectID),
			PVCClass:     h.workspacePVCClass,
			PVCSize:      h.workspacePVCSize,
			PVCMountPath: h.workspacePVCMountPath,
			// What the pod carries, not what the platform would have given it.
			//
			// These two were the platform defaults, so a workspace rebuilt
			// after a restart displayed 500m and 512Mi to somebody who had
			// chosen 1 CPU and 4 GiB - the interface contradicting a number its
			// owner picked, on the screen they would consult to decide whether
			// to pick a bigger one.
			CPU:    firstNonEmptyString(item.CPULimit, h.workspaceCPU),
			Memory: firstNonEmptyString(item.MemoryLimit, h.workspaceMemory),
			// And the pod's own phase rather than the word "running".
			//
			// A workspace killed for memory at eleven was still listed as
			// running at three, because this line said so. Its owner clicks it
			// and gets a proxy error from a screen that told them it was fine.
			Status:      workspaceStatusFromPhase(item.Phase),
			AccessURL:   accessURL,
			AccessToken: item.AccessToken,
			OwnerUserID: lanceur,
			CreatedAt:   createdAt,
		}
		_ = h.workspaceStore.Create(record)
	}
	h.markVanishedWorkspacesStopped(vus)
}

// markVanishedWorkspacesStopped tells the truth about a workspace whose pod is
// no longer there.
//
// The loop above walks the pods the cluster reports and writes a record for
// each. A record whose pod has disappeared entirely - evicted, reaped, deleted
// by hand - is never visited, so it keeps the status it had when it was last
// seen, forever. EMSE carried one marked `running` whose pod had been gone for
// hours, which is the same lie the phase reading above was added to stop: its
// owner clicks it and gets a proxy error from a screen that told them it was
// fine.
//
// Marked, not deleted. The row holds the name its owner chose and the date it
// was created, and a list that silently loses entries is harder to reason about
// than one that says "stopped". The caller has already returned early if the
// runtime listing failed, so an empty set here means an empty cluster rather
// than an unanswered question.
func (h Handlers) markVanishedWorkspacesStopped(seen map[string]struct{}) {
	if h.workspaceStore == nil {
		return
	}
	stored, err := h.workspaceStore.List()
	if err != nil {
		log.Printf("workspaces: cannot read the records to reconcile them: %v", err)
		return
	}
	for _, record := range stored {
		if _, alive := seen[record.ID]; alive {
			continue
		}
		if record.Status == "stopped" {
			continue
		}
		log.Printf("workspaces: %s (pod %s) has no pod in the cluster; recorded as stopped",
			record.ID, record.PodName)
		record.Status = "stopped"
		// Delete then create, because Create does not upsert - the same pair
		// the loop above uses.
		_ = h.workspaceStore.Delete(record.ID)
		_ = h.workspaceStore.Create(record)
	}
}

func normalizeWorkspaceKind(raw string) string {
	kind := strings.ToLower(strings.TrimSpace(raw))
	if allowedWorkspaceIDEs[kind] {
		return kind
	}
	// A kind this build registered without Community knowing about it. That is
	// how an edition adds a tool of its own - the mechanism is here, the tool
	// is not.
	if workspacekind.Allowed(kind) {
		return kind
	}
	return "jupyter"
}

func workspaceAccessURL(kind, workspaceID string) string {
	if registered, ok := workspacekind.Lookup(kind); ok && registered.AccessURL != nil {
		return registered.AccessURL(workspaceID)
	}
	if kind == "vscode" {
		workspaceQuery := url.QueryEscape(workspaceVSCodeFilePath)
		return fmt.Sprintf("/workspaces/%s/?workspace=%s", workspaceID, workspaceQuery)
	}
	if kind == "rstudio" {
		return fmt.Sprintf("/workspaces/%s/", workspaceID)
	}

	return fmt.Sprintf("/workspaces/%s/lab?reset", workspaceID)
}

// ensureProjectInStore puts a project back when its row is missing and a
// workload the platform already knew still points at it.
//
// It exists for one case: the project store lost rows while the workloads
// survived (RECOVERY.md). Without it those workloads belong to nothing and
// vanish from every screen, because every screen finds a workload through its
// project.
//
// What it must not do is invent a project for a workload that is leaving. That
// produced one phantom "Recovered Project <id>" a night for a week on the EMSE
// cluster, each with a fresh identifier, and an administrator had to open and
// delete every one by hand. The cause was not here: the runtime listing
// reported pods that were already terminating, so a project deleted on purpose
// came back while its pod drained. The guard is in ListWorkspaces and
// ListBuilds, which now skip an object with a deletionTimestamp.
//
// A guard was tried here first - recover only for a workload the store already
// knew - and it was wrong twice over. It would not have stopped this (the test
// suite's workspace was known, its record written a minute before the project
// row went), and it defeats the purpose: both stores live in the same database,
// so whatever loses project rows loses workspace rows with them.
func (h Handlers) ensureProjectInStore(projectID string) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return
	}
	items, err := h.projectStore.List()
	if err != nil {
		return
	}
	for _, item := range items {
		if item.ID == projectID {
			return
		}
	}
	shortID := projectID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	_ = h.projectStore.Create(project.Project{
		ID:        projectID,
		Name:      "Recovered Project " + shortID,
		CreatedAt: time.Now().UTC(),
	})
}

func (h Handlers) CreateWorkspace(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	// La matrice decide (ADR-049).
	if !h.requireCapability(w, identity, platformrole.LaunchWorkspace) {
		return
	}
	userID := identity.UserID()

	var req createWorkspaceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON payload"})
		return
	}

	req.ProjectID = strings.TrimSpace(req.ProjectID)
	req.Name = strings.TrimSpace(req.Name)
	req.Image = strings.TrimSpace(req.Image)
	req.StorageSize = strings.TrimSpace(req.StorageSize)
	req.HardwareTier = strings.TrimSpace(req.HardwareTier)
	rawIDE := strings.ToLower(strings.TrimSpace(req.IDE))
	if rawIDE == "" && req.Image != "" {
		// The image decides, when one was named.
		//
		// A caller that picks an environment has made one choice, and the kind
		// is a property of that choice rather than a second decision. Asking
		// for both invites them to disagree, and they did: a launch form showed
		// one environment while holding another, sent that environment's image
		// with the other's kind, and the platform refused a combination nobody
		// had assembled. One field cannot contradict itself.
		//
		// Derived here rather than trusted from the caller, because the same
		// mapping already decides what the image is allowed to run - two
		// answers to "which kind is this image" is how they drift apart.
		rawIDE = h.deriveIDEForImage(req.Image)
	}
	if rawIDE == "" {
		req.IDE = "vscode"
	} else if !allowedWorkspaceIDEs[rawIDE] && !workspacekind.Allowed(rawIDE) {
		// Named from what this build actually registered, rather than from a
		// list written once: a deployment that adds a kind would otherwise
		// refuse it here while accepting it three functions later, and tell the
		// caller its own kind does not exist.
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "ide must be one of: " + strings.Join(workspaceIDEChoices(), ", "),
		})
		return
	} else {
		req.IDE = rawIDE
	}

	// Resolved after the kind is settled, because a kind may ask for a size
	// when the caller named none. Advisory: an unknown id falls through to the
	// platform default rather than refusing - tier names are deployment
	// configuration, and this one is a preference.
	if req.HardwareTier == "" {
		if registered, ok := workspacekind.Lookup(req.IDE); ok && registered.DefaultTier != nil {
			if preferred := strings.TrimSpace(registered.DefaultTier()); preferred != "" {
				if _, exists := h.resolveHardwareTier(preferred); exists {
					req.HardwareTier = preferred
				}
			}
		}
	}
	tier, tierFound := h.resolveHardwareTier(req.HardwareTier)
	if !tierFound {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown hardwareTier"})
		return
	}
	if req.ProjectID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "projectId is required"})
		return
	}
	if req.Name == "" {
		req.Name = req.IDE + "-" + shortID()
	}

	exists, err := h.projectExists(req.ProjectID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to verify project"})
		return
	}
	if !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "project not found"})
		return
	}

	if !h.requireProjectRole(w, req.ProjectID, userID, actionLaunch, "workspace launch") {
		return
	}

	// Idempotency baseline for V1:
	// - if a workspace with the same name already exists in this project, reuse it
	// - if no name is provided, reuse the first workspace already present in this project
	existing, foundExisting, err := h.findExistingWorkspace(req.ProjectID, req.Name, req.IDE)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to check existing workspaces"})
		return
	}
	if foundExisting {
		writeJSON(w, http.StatusOK, existing)
		return
	}

	podName := "wks-" + shortID()
	serviceName := podName
	pvcName := "project-" + sanitizeK8sName(req.ProjectID)
	profilePVCName := "profile-" + sanitizeK8sName(userID)
	profileMountPath := strings.TrimSpace(h.workspaceProfilePVCMountPath)
	if profileMountPath == "" {
		profileMountPath = defaultWorkspaceProfileDir
	}
	projectMountPath := workspaceProjectMountPath
	accessToken := shortID() + shortID()
	workspaceImage := h.workspaceVSCodeImage
	if req.IDE == "vscode" {
		workspaceImage = h.workspaceVSCodeImage
	} else if req.IDE == "jupyter" {
		workspaceImage = h.workspaceJupyterImage
	} else if req.IDE == "rstudio" {
		workspaceImage = h.workspaceRStudioImage
	}
	if registered, ok := workspacekind.Lookup(req.IDE); ok && registered.DefaultImage != nil {
		workspaceImage = strings.TrimSpace(registered.DefaultImage())
	}
	if req.Image != "" {
		workspaceImage = req.Image
	}
	if workspaceImage == "" {
		// The kind is registered and nothing says what to run. Refused plainly:
		// starting some other kind's image would open the wrong application and
		// leave the user explaining that their imaging workspace is an editor.
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "no image is configured for " + req.IDE + " on this platform",
		})
		return
	}
	// A stale revision of the platform's own image is a revision, not a refusal.
	//
	// The launch form is built from a list the browser fetched earlier. When
	// an administrator moves a kind to a new image, every already-loaded list
	// keeps offering the previous tag, and every launch from it is refused -
	// by a message that is accurate and that the person reading it cannot act
	// on, because nothing on their screen says the list is out of date. It
	// happened twice within an hour on 2026-09-24 and blocked a user who had
	// changed nothing.
	//
	// When the request names the same repository as the kind's configured
	// image, it is the same environment one revision behind, so the configured
	// image is used. This does not widen anything: what runs is the platform's
	// own image and never the tag the caller sent, so a caller naming
	// noryx-slicer:anything gets exactly what everybody else gets.
	if configured := h.configuredImageFor(req.IDE); configured != "" && configured != workspaceImage &&
		imageRepository(configured) == imageRepository(workspaceImage) {
		log.Printf("workspaces: %s requested %s, a stale revision of %s; using the configured image",
			req.IDE, workspaceImage, configured)
		workspaceImage = configured
	}
	if !h.workspaceEnvironmentAllowed(req.ProjectID, workspaceImage, req.IDE) {
		// Name the image, and name what was expected.
		//
		// This used to say only "selected environment is not accessible or
		// compatible with <kind>", which describes the verdict and not the
		// reason. Two people chasing it spent an hour comparing a screen
		// against a database because the one fact that settles it - the image
		// the request carried - appeared nowhere. A tag that lags by one
		// revision looks identical in every list and fails only here.
		detail := "the image " + workspaceImage + " is not registered for " + req.IDE + " on this platform"
		if configured := h.configuredImageFor(req.IDE); configured != "" && configured != workspaceImage {
			detail += ", which runs " + configured
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": detail})
		return
	}
	// What actually runs, pinned. Resolved before the quota check so a launch
	// refused by a quota costs one registry HEAD and nothing else.
	imageDigest := h.resolveImageDigest(workspaceImage)
	workspaceImage = pinnedImage(workspaceImage, imageDigest)

	// The quota, before anything is created. Checked here rather than after the
	// pod exists, so a refusal costs nothing and leaves nothing behind.
	if !h.withinProjectQuota(w, req.ProjectID, "workspace", hardwareTierLimits{CPULimit: tier.CPULimit, MemoryLimit: tier.MemoryLimit}) {
		return
	}

	workspaceCommand := []string{"/bin/sh", "/var/run/noryx/bootstrap/bootstrap.sh"}
	workspaceArgs := []string{}
	pvcSize := h.workspacePVCSize
	if h.workspacePVCEnabled {
		normalizedDefaultSize, err := normalizeWorkspaceStorageSize(h.workspacePVCSize)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "invalid workspace PVC default size in server config"})
			return
		}
		pvcSize = normalizedDefaultSize

		// Capacity is a project setting, not a launch option. The person
		// starting a notebook was shown "10 Go" on every launch and had no
		// basis on which to change it; whoever runs the project does.
		if projectItem, found, err := h.projectByID(req.ProjectID); err == nil && found {
			if configured := strings.TrimSpace(projectItem.WorkspaceStorageSize); configured != "" {
				normalizedProjectSize, err := normalizeWorkspaceStorageSize(configured)
				if err != nil {
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "the project has an invalid workspace storage size"})
					return
				}
				pvcSize = normalizedProjectSize
			}
		}

		// A caller that still sends storageSize is answered rather than
		// silently ignored: a request whose field does nothing is worse than
		// one that is refused, because the caller keeps believing it works.
		if req.StorageSize != "" {
			normalizedSize, err := normalizeWorkspaceStorageSize(req.StorageSize)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			if normalizedSize != pvcSize {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "storageSize is a project setting: update the project instead of the workspace"})
				return
			}
		}
	}

	record := workspace.New(
		req.IDE,
		req.ProjectID,
		req.Name,
		workspaceImage,
		podName,
		serviceName,
		tier.CPULimit,
		tier.MemoryLimit,
		"",
		accessToken,
	)
	record.ImageDigest = imageDigest
	// Qui le lance, parce que ce sont ses droits qui le remplissent : les
	// datasets montes trois lignes plus bas sont resolus pour cette identite.
	record.OwnerUserID = userID
	record.AccessURL = workspaceAccessURL(req.IDE, record.ID)
	record.PVCName = pvcName
	record.PVCClass = h.workspacePVCClass
	record.PVCSize = pvcSize
	record.PVCMountPath = projectMountPath

	attachedRepos, attachedDatasets, err := h.resolveProjectWorkspaceResources(req.ProjectID, identity, true)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to resolve project resources"})
		return
	}
	datasourceEnv, err := h.resolveProjectDatasourceEnv(req.ProjectID, userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to resolve project datasources"})
		return
	}
	userSecretData, err := h.workloadEnvData(req.ProjectID, userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to resolve user secrets"})
		return
	}

	// Resolved before the pod, because the answer is reported to the person
	// as well as applied to the network.
	egressProfile := h.workloadEgressProfile(req.ProjectID)

	if h.runtime != nil {
		if h.workspacePVCEnabled {
			workspaceAccessMode := strings.TrimSpace(h.workspacePVCAccessMode)
			if workspaceAccessMode == "" {
				workspaceAccessMode = "ReadWriteMany"
			}
			err = h.runtime.CreatePersistentVolumeClaim(noryxruntime.PersistentVolumeClaimSpec{
				Name:             pvcName,
				StorageClassName: h.workspacePVCClass,
				Size:             pvcSize,
				AccessModes:      []string{workspaceAccessMode},
				Labels: map[string]string{
					"app.kubernetes.io/name": "noryx-workspace-volume",
					"noryx.io/project-id":    req.ProjectID,
				},
			})
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "kubernetes workspace pvc create failed: " + err.Error()})
				return
			}
		}
		if h.workspaceProfilePVCEnabled {
			profileAccessMode := strings.TrimSpace(h.workspaceProfilePVCAccessMode)
			if profileAccessMode == "" {
				profileAccessMode = "ReadWriteMany"
			}
			err = h.runtime.CreatePersistentVolumeClaim(noryxruntime.PersistentVolumeClaimSpec{
				Name:             profilePVCName,
				StorageClassName: h.workspaceProfilePVCClass,
				Size:             h.workspaceProfilePVCSize,
				AccessModes:      []string{profileAccessMode},
				Labels: map[string]string{
					"app.kubernetes.io/name": "noryx-user-profile",
					"noryx.io/user-id":       sanitizeK8sName(userID),
				},
			})
			if err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "kubernetes workspace profile pvc create failed: " + err.Error()})
				return
			}
		}

		volumes := []noryxruntime.PersistentVolumeClaimMount{}
		if h.workspacePVCEnabled {
			volumes = append(volumes, noryxruntime.PersistentVolumeClaimMount{
				ClaimName: pvcName,
				MountPath: projectMountPath,
			})
		}
		if h.workspaceProfilePVCEnabled {
			volumes = append(volumes, noryxruntime.PersistentVolumeClaimMount{
				ClaimName: profilePVCName,
				MountPath: profileMountPath,
			})
		}
		datasetVolumes, err := h.ensureDatasetVolumeMounts(attachedDatasets)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to prepare direct S3 dataset mounts: " + err.Error()})
			return
		}
		// What the project attached, and nothing to decide here.
		//
		// The launch used to ask - datasets, or only the extracts - and nobody
		// understood the question, the person who wrote it included. The
		// project's attachments are the decision: a dataset the project
		// attached is mounted, an extract the project attached is mounted, and
		// the same is true of a workspace, a job, an application and a
		// scheduled job alike.
		volumes = append(volumes, datasetVolumes...)

		// The developer assistant is an Enterprise capability; a Community
		// build returns an empty configuration and the workspace starts
		// without it.
		//
		// It is written even where regulated data is mounted, and that is a
		// decision rather than an oversight.
		//
		// The exposure is real and was measured: the assistant's tools read the
		// filesystem as the person, so on 2026-09-18 one listed an HDS dataset
		// and its contents travelled to the model endpoint - out of the site,
		// through a gateway, to a rented GPU. Withholding the credential closes
		// that, and it was tried: for one commit a workspace mounting health
		// data started without an assistant.
		//
		// It was reverted because it trades the wrong thing. Working on
		// regulated data with current tooling is the reason this platform exists
		// for its first customer; an assistant that switches itself off exactly
		// where the work happens removes the product to protect it. The decision
		// (Stephane, 2026-09-20) is to keep it and say so plainly instead - the
		// launch sheet states where what the assistant reads is sent, before a
		// workspace is created.
		//
		// What actually closes this is the model running inside the site, which
		// makes the question disappear rather than trading it. Until then the
		// platform does not pretend: see docs/WORKSPACES.md.
		continueConfig, err := h.workspaceAssistantConfig(req.IDE, userID, req.ProjectID, record.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create developer assistant token"})
			return
		}
		if anyRegulatedDataset(h.classifications(), attachedDatasets) && strings.TrimSpace(continueConfig) != "" {
			// Recorded on every launch, so the exposure is countable rather than
			// remembered. An audit asking how often this happened has an answer.
			log.Printf("workspace %s: assistant enabled with regulated data mounted; model endpoint is outside the site", record.ID)
		}

		// An extract mounts as a tree of links over the dataset that is
		// already mounted: nothing is copied, and the links are exactly as
		// writable as the dataset mount they point at - which is read-only
		// unless this person holds Write on it. An extract adds no right and
		// removes none; when the dataset is not attached at all, the tree is
		// a filled cache and read-only for everybody.
		extractEntries, extractSkipped, extractToFill := h.extractMountEntries(req.ProjectID, attachedDatasets)
		extractManifest, extractFits := encodeExtractManifest(extractEntries)
		extractRefused := 0
		if !extractFits {
			extractRefused = len(extractEntries)
			extractManifest = ""
		}

		// Les selections dont le projet n'a pas attache le bucket.
		//
		// Elles ne peuvent pas etre des liens : rien ne monte le bucket la ou
		// la charge pourrait le suivre, et c'est la frontiere qu'on veut.
		// Alors le remplisseur monte ces buckets en lecture seule a cote,
		// recopie les objets listes dans un cache partage par l'installation,
		// et la charge recoit le sous-arbre du cache. Le bucket n'est jamais
		// monte la ou la personne travaille.
		//
		// Le cache est partage, donc une deuxieme equipe sur la meme
		// selection ne paie rien. L'autorite a ete verifiee une fois, au
		// moment ou l'extrait a ete attache au projet.
		// Les selections dont le projet n'a pas attache le bucket : l'arbre
		// arrive en volume depuis le cache, et le remplisseur le peuple a cote.
		extractTree, extractFiller, err := h.extractFillFor(podName, record.Image, extractMountFromParts(extractManifest, extractRefused, extractSkipped, extractToFill))
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		if extractTree != nil {
			volumes = append(volumes, *extractTree)
		}

		bootstrapScript := workspaceBootstrapScript(
			req.IDE,
			record.ID,
			accessToken,
			gitAuthorName(identity),
			gitAuthorEmail(identity),
			h.shouldSeedFirstProjectExamples(req.ProjectID, userID),
			profileMountPath,
			projectMountPath,
			attachedRepos,
			len(attachedDatasets),
			continueConfig,
			h.publicURL,
			// Des liens seulement quand l'arbre n'arrive pas en volume : les
			// deux veulent le meme /extracts, et un montage en lecture seule
			// ne se laisse pas remplir de liens.
			extractManifest != "" && extractTree == nil,
			extractRefused,
			extractSkipped,
		)
		workspaceArgs = nil
		bootstrapSecretName := podName + "-bootstrap"
		err = h.runtime.CreateSecret(noryxruntime.SecretSpec{
			Name: bootstrapSecretName,
			Data: bootstrapSecretData(bootstrapScript, extractManifest),
			Labels: map[string]string{
				"app.kubernetes.io/name": "noryx-workspace-bootstrap",
				"noryx.io/workspace-id":  record.ID,
			},
		})
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "kubernetes workspace bootstrap secret create failed: " + err.Error()})
			return
		}
		userSecretName := podName + "-user-secrets"
		if len(userSecretData) > 0 {
			err = h.runtime.CreateSecret(noryxruntime.SecretSpec{
				Name: userSecretName,
				Data: userSecretData,
				Labels: map[string]string{
					"app.kubernetes.io/name": "noryx-workload-user-secrets",
					"noryx.io/workspace-id":  record.ID,
				},
			})
			if err != nil {
				_ = h.runtime.DeleteSecret(bootstrapSecretName)
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "kubernetes workspace user secret create failed: " + err.Error()})
				return
			}
		}

		envVars := []noryxruntime.EnvVar{
			{Name: "HOME", Value: "/home/noryx"},
			{Name: "PIP_CACHE_DIR", Value: profileMountPath + "/pip-cache"},
			{Name: "OPENVSCODE_DATA_DIR", Value: profileMountPath + "/vscode"},
			{Name: "JUPYTER_CONFIG_DIR", Value: profileMountPath + "/jupyter/config"},
			{Name: "JUPYTERLAB_SETTINGS_DIR", Value: profileMountPath + "/jupyter/lab/user-settings"},
		}
		envVars = append(envVars, h.artifactEndpointEnv()...)
		envVars = append(envVars, datasourceEnv...)
		// Last, so a project's own secrets can override the platform's
		// defaults rather than the other way round.
		envVars = append(envVars, secretEnvRefs(userSecretName, userSecretData)...)

		err = h.runtime.CreatePod(noryxruntime.PodSpec{
			PodName: podName,
			// The group the shipped images run as, so a new volume is writable.
			//
			// Every environment image does `useradd -m noryx` and `USER noryx`,
			// which is 1000:1000, and a freshly provisioned volume belongs to
			// root. Mounted over /home/noryx/.noryx-profile that made the
			// bootstrap die on its first write - "cannot create
			// .noryx-profile/jupyter/config/jupyter_server_config.py:
			// Permission denied", exit 2, before the IDE ever started.
			//
			// It hit the first workspace of any user whose profile volume did
			// not exist yet, so it was invisible to everybody already working
			// and fatal to every new arrival. The daily platform check is a new
			// user every night, and it had been red since 2026-09-23 behind an
			// earlier failure.
			//
			// 1000 as a literal, like the file browser already does for the
			// same images (project_files.go).
			FSGroup: 1000,
			Image:   record.Image,
			Command: workspaceCommand,
			Args:    workspaceArgs,
			// Beside the main container, not before it: somebody starts
			// working on the first file rather than waiting for the last.
			Sidecar:                 extractFiller,
			Env:                     envVars,
			Ports:                   []int{8888},
			ReadinessPort:           8888,
			CPURequest:              tier.CPURequest,
			CPULimit:                tier.CPULimit,
			MemRequest:              tier.MemoryRequest,
			MemLimit:                tier.MemoryLimit,
			EphemeralStorageRequest: tier.EphemeralStorageRequest,
			EphemeralStorageLimit:   tier.EphemeralStorageLimit,
			PullSecret:              h.registryPullSecret,
			Volumes:                 volumes,
			Secrets: []noryxruntime.SecretMount{{
				SecretName: bootstrapSecretName,
				MountPath:  "/var/run/noryx/bootstrap",
				ReadOnly:   true,
			}},
			Labels: withEgressProfile(map[string]string{
				"app.kubernetes.io/name":  "noryx-workspace",
				"noryx.io/project-id":     req.ProjectID,
				"noryx.io/workspace-id":   record.ID,
				"noryx.io/workspace-pod":  podName,
				"noryx.io/workspace-kind": req.IDE,
				"noryx.io/hardware-tier":  tier.ID,
			}, egressProfile),
		})
		if err != nil {
			_ = h.runtime.DeleteSecret(bootstrapSecretName)
			_ = h.runtime.DeleteSecret(userSecretName)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "kubernetes workspace pod launch failed: " + err.Error()})
			return
		}

		err = h.runtime.CreateService(noryxruntime.ServiceSpec{
			Name: serviceName,
			Selector: map[string]string{
				"noryx.io/workspace-pod": podName,
			},
			Port: 8888,
		})
		if err != nil {
			_ = h.runtime.DeletePod(podName)
			_ = h.runtime.DeleteSecret(bootstrapSecretName)
			_ = h.runtime.DeleteSecret(userSecretName)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "kubernetes workspace service creation failed: " + err.Error()})
			return
		}
	}

	if err := h.workspaceStore.Create(record); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save workspace"})
		return
	}

	// Ce que cette session a recu, nomme a l'ouverture.
	//
	// Une lecture faite dans un workspace ne passe pas par cette API : le
	// bucket est monte par le pilote CSI et geesefs parle a l'objet
	// directement. Le journal ne peut donc pas dire ce qui a ete lu dedans,
	// mais il doit au moins dire ce qui y etait - sinon, six mois plus tard,
	// personne ne peut repondre a « cette personne avait-elle acces a cette
	// etude ce jour-la », alors que les droits ont change depuis.
	montes := make([]string, 0, len(attachedDatasets))
	reglementes := 0
	for _, item := range attachedDatasets {
		montes = append(montes, item.Name)
		if h.isRegulatedClassification(item.Classification) {
			reglementes++
		}
	}
	h.emitAudit(r, userID, "workspace.launch", "workspace", record.ID, record.ProjectID, "success", "", map[string]any{
		"name":         record.Name,
		"ide":          record.Kind,
		"podName":      record.PodName,
		"serviceName":  record.ServiceName,
		"image":        record.Image,
		"hardwareTier": tier.ID,
		"datasets":     montes,
		"regulated":    reglementes,
		"withheld":     h.attachmentsWithheldFrom(req.ProjectID, identity),
		"egress":       egressProfile,
		// What the co-mount rule took from this session, so the trail can
		// answer "was this writable that day" without re-deriving the rule
		// from the classifications of the time.
		"readOnlyForCoMount": readOnlyForCoMount(attachedDatasets),
	})
	// Dit au lancement, le seul moment ou quelqu'un regarde.
	record.Withheld = h.attachmentsWithheldFrom(req.ProjectID, identity)
	record.EgressProfile = egressProfile
	record.ReadOnlyMounts = readOnlyForCoMount(attachedDatasets)
	writeJSON(w, http.StatusCreated, record)
}

func (h Handlers) findExistingWorkspace(projectID, workspaceName, kind string) (workspace.Workspace, bool, error) {
	items, err := h.workspaceStore.List()
	if err != nil {
		return workspace.Workspace{}, false, err
	}

	workspaceName = strings.TrimSpace(workspaceName)
	for _, item := range items {
		if item.ProjectID != projectID {
			continue
		}
		if normalizeWorkspaceKind(item.Kind) != normalizeWorkspaceKind(kind) {
			continue
		}
		if workspaceName == "" || strings.EqualFold(strings.TrimSpace(item.Name), workspaceName) {
			return item, true, nil
		}
	}
	return workspace.Workspace{}, false, nil
}

func normalizeWorkspaceStorageSize(raw string) (string, error) {
	size := strings.TrimSpace(raw)
	matches := workspaceStorageSizePattern.FindStringSubmatch(size)
	if len(matches) != 3 {
		return "", fmt.Errorf("storageSize must match <number><unit>, example: 10Gi or 20G")
	}
	unit, ok := workspaceStorageUnits[strings.ToLower(matches[2])]
	if !ok {
		return "", fmt.Errorf("storageSize unit must be one of: Mi, Gi, Ti, M, G, T")
	}
	return matches[1] + unit, nil
}

func sanitizeK8sName(raw string) string {
	lowered := strings.ToLower(strings.TrimSpace(raw))
	if lowered == "" {
		return shortID()
	}
	var b strings.Builder
	lastDash := false
	for _, r := range lowered {
		isAZ09 := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAZ09 {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			b.WriteRune('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = shortID()
	}
	if len(out) > 50 {
		out = out[:50]
	}
	return strings.Trim(out, "-")
}

// attachmentsWithheldFrom names what this project attaches and this person is
// not given.
//
// The resolver below drops both cases with a bare `continue`: a dataset the
// launcher holds no read on, and a repository belonging to somebody else - a
// repository is personal, which is the decision and not an oversight.
// Dropping them is right; dropping them silently is what made "my data is not
// there" unanswerable. It asks the same two functions rather than restating
// their rules, so the list cannot drift from the filter.
func (h Handlers) attachmentsWithheldFrom(projectID string, identity auth.Identity) []string {
	userID := identity.UserID()
	withheld := []string{}
	if ids, err := h.projectResourceStore.ListProjectDatasetIDs(projectID); err == nil {
		for _, id := range ids {
			item, found, err := h.datasetStore.GetByID(id)
			if err != nil || !found || h.canReadDataset(item, identity) {
				continue
			}
			withheld = append(withheld, fallbackResourceName(item.Name, item.ID))
		}
	}
	if h.repositoryStore == nil {
		return withheld
	}
	if ids, err := h.projectResourceStore.ListProjectRepositoryIDs(projectID); err == nil {
		for _, id := range ids {
			item, found, err := h.repositoryStore.GetByID(id)
			if err != nil || !found || strings.EqualFold(strings.TrimSpace(item.OwnerUserID), strings.TrimSpace(userID)) {
				continue
			}
			withheld = append(withheld, fallbackResourceName(item.Name, item.ID))
		}
	}
	return withheld
}

func (h Handlers) resolveProjectWorkspaceResources(projectID string, identity auth.Identity, includeExternalDatasets bool) ([]workspaceAttachedRepo, []workspaceAttachedDataset, error) {
	userID := identity.UserID()
	repoIDs, err := h.projectResourceStore.ListProjectRepositoryIDs(projectID)
	if err != nil {
		return nil, nil, err
	}
	attachedRepos := make([]workspaceAttachedRepo, 0, len(repoIDs))
	for _, repoID := range repoIDs {
		item, found, err := h.repositoryStore.GetByID(repoID)
		if err != nil {
			return nil, nil, err
		}
		if !found || item.OwnerUserID != userID {
			continue
		}
		if item.AuthSecretName != "" {
			if _, err := h.resolveRepositorySecretValueForWorkspace(userID, item.AuthSecretName); err != nil {
				return nil, nil, fmt.Errorf("repository %s credentials: %w", item.Name, err)
			}
		}
		attachedRepos = append(attachedRepos, workspaceAttachedRepo{
			Name:           fallbackResourceName(item.Name, item.ID),
			URL:            strings.TrimSpace(item.URL),
			AuthSecretName: strings.TrimSpace(item.AuthSecretName),
			AuthEnvName:    repositoryAuthEnvName(item.AuthSecretName),
			DefaultRef:     strings.TrimSpace(item.DefaultRef),
			GitAuthorName:  strings.TrimSpace(item.GitAuthorName),
			GitAuthorEmail: strings.TrimSpace(item.GitAuthorEmail),
		})
	}

	datasetIDs, err := h.projectResourceStore.ListProjectDatasetIDs(projectID)
	if err != nil {
		return nil, nil, err
	}
	attachedDatasets := make([]workspaceAttachedDataset, 0, len(datasetIDs))
	for _, datasetID := range datasetIDs {
		item, found, err := h.datasetStore.GetByID(datasetID)
		if err != nil {
			return nil, nil, err
		}
		if !found || !h.canReadDataset(item, identity) {
			continue
		}
		if item.Provider != "minio" && !includeExternalDatasets {
			continue
		}
		attached := workspaceAttachedDataset{
			ID:             item.ID,
			Name:           fallbackResourceName(item.Name, item.ID),
			Bucket:         strings.TrimSpace(item.Bucket),
			Prefix:         strings.Trim(strings.TrimSpace(item.Prefix), "/"),
			ReadOnly:       !h.canWriteDataset(item, identity),
			Classification: strings.TrimSpace(item.Classification),
		}
		if item.Provider == "minio" {
			attached.Endpoint, err = nodeReachableKubernetesServiceEndpoint(h.minioEndpoint, net.LookupHost)
			if err != nil {
				return nil, nil, fmt.Errorf("resolve local dataset mount endpoint: %w", err)
			}
			attached.AccessKey = h.minioAccessKey
			attached.SecretKey = h.minioSecretKey
			attached.UseSSL = h.minioUseSSL
		} else {
			credentialUserID := item.CredentialUserID
			if credentialUserID == "" {
				credentialUserID = item.OwnerUserID
			}
			credentialItem, found, err := h.secretStore.GetByName(credentialUserID, item.CredentialName)
			if err != nil {
				return nil, nil, err
			}
			if !found {
				return nil, nil, fmt.Errorf("dataset S3 credentials not found: %s", item.Name)
			}
			decrypted, err := security.DecryptString(h.secretsMasterKey, credentialItem.ValueEncrypted)
			if err != nil {
				return nil, nil, err
			}
			var credential datasetS3Credential
			if err := json.Unmarshal([]byte(decrypted), &credential); err != nil {
				return nil, nil, err
			}
			endpoint, err := url.Parse(item.Endpoint)
			if err != nil || endpoint.Host == "" {
				return nil, nil, fmt.Errorf("invalid dataset endpoint: %s", item.Name)
			}
			attached.Endpoint = endpoint.Host
			attached.AccessKey = credential.AccessKey
			attached.SecretKey = credential.SecretKey
			attached.UseSSL = strings.EqualFold(endpoint.Scheme, "https")
		}
		attachedDatasets = append(attachedDatasets, attached)
	}

	// The last word on what is writable, applied here so that every workload
	// goes through it: see regulated_comount.go. The exemption is read here,
	// the only place that knows whose workload this is.
	exempt := h.can(identity, platformrole.WriteBesideRegulatedData)
	return attachedRepos, applyRegulatedCoMountRule(h.classifications(), attachedDatasets, exempt), nil
}

func nodeReachableKubernetesServiceEndpoint(endpoint string, lookupHost func(string) ([]string, error)) (string, error) {
	raw := strings.TrimSpace(endpoint)
	if raw == "" {
		return "", nil
	}
	scheme := ""
	hostPort := raw
	if parsed, err := url.Parse(raw); err == nil && parsed.Host != "" {
		scheme = parsed.Scheme + "://"
		hostPort = parsed.Host
	}
	parsed, err := url.Parse("//" + hostPort)
	if err != nil || parsed.Hostname() == "" {
		return "", fmt.Errorf("invalid endpoint %q", endpoint)
	}
	hostname := parsed.Hostname()
	if !strings.Contains(hostname, ".svc.") && !strings.HasSuffix(hostname, ".svc") {
		return raw, nil
	}
	addresses, err := lookupHost(hostname)
	if err != nil || len(addresses) == 0 {
		if err == nil {
			err = fmt.Errorf("no address returned")
		}
		return "", fmt.Errorf("resolve %s: %w", hostname, err)
	}
	resolved := addresses[0]
	if parsed.Port() != "" {
		resolved = net.JoinHostPort(resolved, parsed.Port())
	}
	return scheme + resolved, nil
}

// readOnlyMounts is the same mounts, refused write.
func readOnlyMounts(mounts []noryxruntime.PersistentVolumeClaimMount) []noryxruntime.PersistentVolumeClaimMount {
	out := make([]noryxruntime.PersistentVolumeClaimMount, 0, len(mounts))
	for _, mount := range mounts {
		mount.ReadOnly = true
		out = append(out, mount)
	}
	return out
}

func (h Handlers) ensureDatasetVolumeMounts(attachedDatasets []workspaceAttachedDataset) ([]noryxruntime.PersistentVolumeClaimMount, error) {
	mounts := make([]noryxruntime.PersistentVolumeClaimMount, 0, len(attachedDatasets))
	for _, item := range attachedDatasets {
		volumeName := "dataset-" + sanitizeK8sName(item.ID)
		endpoint := strings.TrimSpace(item.Endpoint)
		if !strings.Contains(endpoint, "://") {
			scheme := "http://"
			if item.UseSSL {
				scheme = "https://"
			}
			endpoint = scheme + endpoint
		}
		if err := h.runtime.EnsureS3Volume(noryxruntime.S3VolumeSpec{
			Name:      volumeName,
			Bucket:    item.Bucket,
			Prefix:    item.Prefix,
			Endpoint:  endpoint,
			AccessKey: item.AccessKey,
			SecretKey: item.SecretKey,
			Labels: map[string]string{
				"app.kubernetes.io/name": "noryx-dataset-volume",
				"noryx.io/dataset-id":    item.ID,
			},
		}); err != nil {
			return nil, err
		}
		mounts = append(mounts, noryxruntime.PersistentVolumeClaimMount{
			ClaimName: volumeName,
			MountPath: workspaceDatasetsPath + "/" + sanitizeWorkspacePathName(item.Name),
			ReadOnly:  item.ReadOnly,
		})
	}
	return mounts, nil
}

func (h Handlers) ensureProjectVolume(projectID string) ([]noryxruntime.PersistentVolumeClaimMount, error) {
	if !h.workspacePVCEnabled {
		return nil, nil
	}
	accessMode := strings.TrimSpace(h.workspacePVCAccessMode)
	if accessMode == "" {
		accessMode = "ReadWriteMany"
	}
	pvcName := "project-" + sanitizeK8sName(projectID)
	if err := h.runtime.CreatePersistentVolumeClaim(noryxruntime.PersistentVolumeClaimSpec{
		Name:             pvcName,
		StorageClassName: h.workspacePVCClass,
		Size:             h.workspacePVCSize,
		AccessModes:      []string{accessMode},
		Labels: map[string]string{
			"app.kubernetes.io/name": "noryx-workspace-volume",
			"noryx.io/project-id":    projectID,
		},
	}); err != nil {
		return nil, err
	}
	return []noryxruntime.PersistentVolumeClaimMount{{
		ClaimName: pvcName,
		MountPath: workspaceProjectMountPath,
	}}, nil
}

func (h Handlers) resolveRepositorySecretValueForWorkspace(userID, secretName string) (string, error) {
	item, found, err := h.secretStore.GetByName(userID, strings.TrimSpace(secretName))
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("repository auth secret not found: %s", secretName)
	}
	if item.ExpiresAt != nil && time.Now().UTC().After(*item.ExpiresAt) {
		return "", fmt.Errorf("repository auth secret expired: %s", secretName)
	}
	if strings.TrimSpace(h.secretsMasterKey) == "" {
		return "", fmt.Errorf("secrets encryption key is not configured")
	}
	value, err := security.DecryptString(h.secretsMasterKey, item.ValueEncrypted)
	if err != nil {
		return "", err
	}
	return value, nil
}

func repositoryAuthEnvName(secretName string) string {
	if strings.TrimSpace(secretName) == "" {
		return ""
	}
	return userSecretEnvName(secretName)
}

// A clone that fails says so, and tries once more without the shortcut.
//
// Both branches used to end in "|| true", which keeps a workspace starting
// when one repository is unreachable - right, and a workspace that refuses to
// start because a repository moved would be worse. But it also swallowed the
// reason: the person saw a missing directory and concluded the platform had
// ignored their repository, and the only evidence was gone. Azure DevOps
// cloning was reported broken on 2026-09-26 with nothing to diagnose from, on
// either cluster, in fourteen days of logs.
//
// So the outcome is announced, with the repository's name and address, and a
// failed shallow clone is retried in full. "--depth 1" is our optimisation,
// not the user's requirement: some servers - Azure DevOps Server among the
// ones commonly reported - serve a full clone where they refuse a shallow one.
// Trying the cheap one first costs nothing when it works and stops being a
// silent dead end when it does not.
func repositoryBootstrapLines(repo workspaceAttachedRepo, repoDir string) []string {
	clonePrefix := ""
	if repo.AuthEnvName != "" {
		askPass := "/tmp/noryx-git-askpass-" + sanitizeWorkspacePathName(repo.Name)
		credentialHelper := "/tmp/noryx-git-credential-" + sanitizeWorkspacePathName(repo.Name)
		clonePrefix = fmt.Sprintf("GIT_ASKPASS=%s GIT_TERMINAL_PROMPT=0 ", shellQuote(askPass))
		// The stored secret carries either "user:token" or a bare token.
		//
		// That convention existed in only one of the two places that needed
		// it. Validation split it and authenticated correctly, so "Tester"
		// reported the repository reachable; the clone sent the whole string
		// as the password under a hardcoded "oauth2" username and failed. A
		// person following the advice the interface itself gives - "for Azure
		// DevOps, store the secret as user:personal-access-token" - got a
		// repository that validated and would not clone, which is the worst
		// of the three possible outcomes because the screen says it is fine.
		//
		// Split inside each script rather than in Go: the secret reaches the
		// pod as an environment variable and never passes through this
		// process. Per script rather than in exported variables, so two
		// attached repositories cannot hand each other their credentials.
		splitSecret := []string{
			fmt.Sprintf("secret=$%s", repo.AuthEnvName),
			"case \"$secret\" in",
			"  *:*) user=${secret%%:*}; pass=${secret#*:} ;;",
			"  *) user=oauth2; pass=$secret ;;",
			"esac",
		}
		lines := []string{fmt.Sprintf("cat > %s <<'EOF'", shellQuote(askPass)), "#!/bin/sh"}
		lines = append(lines, splitSecret...)
		lines = append(lines,
			"case \"$1\" in",
			"  *Username*) printf '%s\\n' \"$user\" ;;",
			"  *) printf '%s\\n' \"$pass\" ;;",
			"esac",
			"EOF",
			fmt.Sprintf("chmod 700 %s", shellQuote(askPass)),
			fmt.Sprintf("cat > %s <<'EOF'", shellQuote(credentialHelper)),
			"#!/bin/sh",
			"[ \"$1\" = get ] || exit 0",
		)
		lines = append(lines, splitSecret...)
		lines = append(lines,
			"printf 'username=%s\\n' \"$user\"",
			"printf 'password=%s\\n' \"$pass\"",
			"EOF",
		)
		return append(lines, repositoryCloneLines(repo, repoDir, clonePrefix, credentialHelper)...)
	}
	return []string{
		fmt.Sprintf("if [ -d %s/.git ]; then", shellQuote(repoDir)),
		fmt.Sprintf("  git -C %s pull --ff-only || echo '[bootstrap] pull failed for %s; the working copy is unchanged'", shellQuote(repoDir), repo.Name),
		"else",
		fmt.Sprintf("  git clone --depth 1 %s %s || {", shellQuote(strings.TrimSpace(repo.URL)), shellQuote(repoDir)),
		fmt.Sprintf("    echo '[bootstrap] shallow clone of %s failed, retrying in full'", repo.Name),
		fmt.Sprintf("    git clone %s %s || echo '[bootstrap] CLONE FAILED for %s (%s); the workspace starts without it'", shellQuote(strings.TrimSpace(repo.URL)), shellQuote(repoDir), repo.Name, strings.TrimSpace(repo.URL)),
		"  }",
		"fi",
	}
}

// repositoryCloneLines is the clone itself, shared by both credential paths.
func repositoryCloneLines(repo workspaceAttachedRepo, repoDir, clonePrefix, credentialHelper string) []string {
	return []string{
		fmt.Sprintf("chmod 700 %s", shellQuote(credentialHelper)),
		fmt.Sprintf("if [ -d %s/.git ]; then", shellQuote(repoDir)),
		fmt.Sprintf("  %sgit -C %s pull --ff-only || echo '[bootstrap] pull failed for %s; the working copy is unchanged'", clonePrefix, shellQuote(repoDir), repo.Name),
		"else",
		fmt.Sprintf("  %sgit clone --depth 1 %s %s || {", clonePrefix, shellQuote(strings.TrimSpace(repo.URL)), shellQuote(repoDir)),
		fmt.Sprintf("    echo '[bootstrap] shallow clone of %s failed, retrying in full'", repo.Name),
		fmt.Sprintf("    %sgit clone %s %s || echo '[bootstrap] CLONE FAILED for %s (%s); the workspace starts without it'", clonePrefix, shellQuote(strings.TrimSpace(repo.URL)), shellQuote(repoDir), repo.Name, strings.TrimSpace(repo.URL)),
		"  }",
		"fi",
		fmt.Sprintf("if [ -d %s/.git ]; then git -C %s config --replace-all credential.helper ''; fi", shellQuote(repoDir), shellQuote(repoDir)),
		fmt.Sprintf("if [ -d %s/.git ]; then git -C %s config --add credential.helper %s; fi", shellQuote(repoDir), shellQuote(repoDir), shellQuote("!"+credentialHelper)),
		fmt.Sprintf("if [ -d %s/.git ]; then git -C %s config credential.interactive never; fi", shellQuote(repoDir), shellQuote(repoDir)),
	}
}

func fallbackResourceName(name, fallback string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		trimmed = strings.TrimSpace(fallback)
	}
	return sanitizeWorkspacePathName(trimmed)
}

func sanitizeWorkspacePathName(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "resource-" + shortID()
	}
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(strings.ReplaceAll(b.String(), "--", "-"), "-.")
	if out == "" {
		return "resource-" + shortID()
	}
	return out
}

func shellQuote(raw string) string {
	return "'" + strings.ReplaceAll(raw, "'", "'\"'\"'") + "'"
}

func workspaceBootstrapScript(
	kind string,
	workspaceID string,
	accessToken string,
	gitUserName string,
	gitUserEmail string,
	seedFirstProjectExamples bool,
	profileMountPath,
	projectMountPath string,
	attachedRepos []workspaceAttachedRepo,
	datasetMountCount int,
	continueConfig string,
	publicURL string,
	hasExtractManifest bool,
	refusedExtractFiles int,
	skippedExtracts []string,
) string {
	lines := []string{
		"set -e",
		fmt.Sprintf("mkdir -p %s %s %s", projectMountPath, workspaceReposPath, workspaceDatasetsPath),
		// 2>/dev/null: the directory belongs to root on a Longhorn volume and the
		// workspace user cannot chmod it. The attempt is harmless and the failure
		// is not worth the line it printed at the top of every workspace log, on
		// a screen somebody reads when they are already worried.
		fmt.Sprintf("if [ -d %s/lost+found ]; then (chmod 755 %s/lost+found 2>/dev/null || sudo chmod 755 %s/lost+found 2>/dev/null || true); fi", projectMountPath, projectMountPath, projectMountPath),
		"echo NORYX_WS_BOOTSTRAP_V2 >/tmp/noryx-bootstrap-version || true",
		fmt.Sprintf("echo repos=%d datasets=%d >/tmp/noryx-resource-count || true", len(attachedRepos), datasetMountCount),
		fmt.Sprintf("mkdir -p %s %s %s %s %s",
			profileMountPath,
			profileMountPath+"/vscode",
			profileMountPath+"/jupyter/config",
			profileMountPath+"/jupyter/lab/user-settings",
			profileMountPath+"/pip-cache",
		),
		fmt.Sprintf("git config --file %s user.name %s", shellQuote(profileMountPath+"/gitconfig"), shellQuote(gitUserName)),
		fmt.Sprintf("git config --file %s user.email %s", shellQuote(profileMountPath+"/gitconfig"), shellQuote(gitUserEmail)),
		fmt.Sprintf("ln -sfn %s /home/noryx/.gitconfig", shellQuote(profileMountPath+"/gitconfig")),
	}

	// Les requirements, par la fonction partagee et non par une copie.
	//
	// Son commentaire annonce « written once for applications and jobs », et
	// la copie vivait encore ici, avec ce que l'autre avait corrige : un
	// `|| true` sur chaque pip et un succes imprime quoi qu'il arrive. Donc un
	// workspace dont le venv de projet appartenait a root installait dans le
	// vide, annoncait que tout allait bien, et la personne decouvrait
	// « not found » une heure plus tard dans son notebook. La panne de
	// septembre, restee vivante de ce cote-ci pendant que l'autre etait
	// reparee - une correction appliquee a une moitie d'un code duplique est
	// une correction qu'on refera.
	//
	// Elle apporte aussi le choix de venv : un venv qu'on ne peut pas ecrire
	// est remplace par un venv a soi plutot que subi.
	lines = append(lines, requirementsBootstrapLines()...)

	lines = append(lines, []string{
		// Cleanup legacy symlink shortcuts previously created in /mnt.
		fmt.Sprintf("rm -f %s/home %s/repos %s/datasets || true", projectMountPath, projectMountPath, projectMountPath),
		// Take back a profile directory an earlier root wrote into.
		//
		// Workspaces ran as root for a while, and what they created in the
		// profile volume stayed root-owned 0755. The volume root is 0777 so
		// most of the tree is writable, but those directories and the files
		// in them are not - and the line below rewrites one of those files on
		// every start.
		//
		// Three volumes on EMSE carried that residue on 2026-10-01, two of
		// them belonging to people who simply could not start a workspace any
		// more. Repaired here rather than by hand, because the next
		// installation will have the same history and nobody will remember.
		//
		// sudo is available in the shipped images; if it is not, the write
		// below is the one that has to survive, and it does.
		fmt.Sprintf("if [ ! -w %s ]; then (sudo chown -R noryx:noryx %s 2>/dev/null || true); fi",
			shellQuote(profileMountPath+"/jupyter/config"), shellQuote(profileMountPath)),
		// Hide filesystem housekeeping entries in IDE explorers.
		//
		// Tolerated rather than fatal. This file hides __pycache__ in a file
		// explorer; the script runs under `set -e`, so a profile directory it
		// could not write cost the whole workspace - "Permission denied", exit
		// 2, before the IDE started, and the person was told their workspace
		// had failed. A workspace missing one cosmetic setting is a workspace.
		fmt.Sprintf("if ! cat > %s <<'EOF'", shellQuote(profileMountPath+"/jupyter/config/jupyter_server_config.py")),
		"c = get_config()",
		"c.ContentsManager.hide_globs = ['__pycache__', '*.pyc', 'lost+found']",
		"EOF",
		"then",
		"  echo '[bootstrap] the jupyter config could not be written; continuing without it'",
		"fi",
	}...)
	if seedFirstProjectExamples {
		lines = append(lines, workspaceSeedExamplesLines(projectMountPath)...)
	}
	// Before the extracts and the repositories: whatever they do next may want
	// to install something, and apt pointing at an unreachable archive hangs
	// rather than refuses.
	lines = append(lines, debMirrorBootstrapLines()...)
	lines = append(lines, extractBootstrapLines(projectMountPath, hasExtractManifest, refusedExtractFiles, skippedExtracts)...)

	for _, repo := range attachedRepos {
		repoDir := workspaceReposPath + "/" + sanitizeWorkspacePathName(repo.Name)
		repoRef := strings.TrimSpace(repo.DefaultRef)
		lines = append(lines, repositoryBootstrapLines(repo, repoDir)...)
		if repoRef != "" {
			lines = append(lines,
				fmt.Sprintf("if [ -d %s/.git ]; then", shellQuote(repoDir)),
				fmt.Sprintf("  git -C %s fetch --all --tags || true", shellQuote(repoDir)),
				fmt.Sprintf("  git -C %s checkout %s || true", shellQuote(repoDir), shellQuote(repoRef)),
				"fi",
			)
		}
		if repo.GitAuthorName != "" {
			lines = append(lines, fmt.Sprintf("if [ -d %s/.git ]; then git -C %s config user.name %s; fi", shellQuote(repoDir), shellQuote(repoDir), shellQuote(repo.GitAuthorName)))
		}
		if repo.GitAuthorEmail != "" {
			lines = append(lines, fmt.Sprintf("if [ -d %s/.git ]; then git -C %s config user.email %s; fi", shellQuote(repoDir), shellQuote(repoDir), shellQuote(repo.GitAuthorEmail)))
		}
	}

	ideCommandPrefix := "exec "
	ideCommandSuffix := ""

	if kind == "vscode" {
		lines = append(lines,
			fmt.Sprintf("mkdir -p %s %s", shellQuote(profileMountPath+"/vscode/data/Machine"), shellQuote(profileMountPath+"/vscode/extensions")),
		)
		// Deliver the image's extensions again once the image has moved.
		//
		// The copy used to run only into an empty directory, which meant once
		// per profile volume, ever. Rebuilding the image therefore reached
		// nobody who had already opened a workspace: somebody who started in
		// August kept August's extensions for good, and a nightly rebuild
		// carrying security fixes would have produced an image no one received.
		//
		// The image carries a build marker and the profile remembers the last
		// one it was given, so this runs exactly once per new image, before
		// the editor starts. Not beside it: the background updater that did
		// this while VS Code was reading the directory left the workbench
		// blank for three and a half minutes.
		//
		// What is copied and what is not. Extension directories are merged
		// over, so anything somebody installed themselves survives, and
		// extensions.json is deleted rather than replaced - it is VS Code's
		// manifest of the directory, and overwriting it with the image's would
		// erase every extension the person had added. Removed, it is rebuilt
		// from what is actually on disk. Machine settings are refreshed the
		// same way: they are the platform's layer, and user settings live
		// elsewhere and are never touched.
		//
		// An image built before the marker existed keeps the old behaviour -
		// fill an empty directory, otherwise leave it alone.
		extensionsDir := profileMountPath + "/vscode/extensions"
		machineSettings := profileMountPath + "/vscode/data/Machine/settings.json"

		// The image's extensions are no longer copied here, and this block is
		// what undoes the copies already made.
		//
		// They now live in the editor's own extensions directory, loaded as
		// system extensions like the language support that makes it an editor.
		// A profile that was seeded before that change holds its own copy of
		// each of them, so the same extension would be present twice - once
		// from the image, once from the profile - and the profile's copy, being
		// a user extension, wins. That is the stale version of an extension
		// nobody can see is stale.
		//
		// So: any directory in the profile whose name also exists in the
		// image's extensions directory is the image's, and is removed. The
		// generic built-ins were never copied into a profile, so matching by
		// name cannot take anything a person installed themselves. Whatever
		// else is in there is theirs, and is left exactly as it is.
		lines = append(lines,
			// Matched on the extension's identity, not its directory name.
			//
			// A directory is named <publisher>.<name>-<version>[-<target>], so
			// comparing names exactly misses the case that matters most: the
			// image has a newer version of the same extension. Measured on
			// 2026-12-03, the first run of this cleanup left
			// charliermarsh.ruff-2026.92.0 in a profile while the image
			// carried 2026.98.0 - the two coexisted, and the profile's copy,
			// being a user extension, won. A stale extension, silently
			// preferred, which is exactly what this block exists to prevent.
			//
			// The version is stripped at the first dash followed by a digit,
			// which leaves the identifier for every form these names take:
			// ms-python.vscode-pylance-2026.4.1 and
			// ms-toolsai.jupyter-keymap-1.1.2 both reduce correctly, and a
			// built-in with no version in its name is unchanged.
			"if [ -d /opt/openvscode-server/extensions ]; then",
			"  noryx_fournies=\"\"",
			"  for noryx_img in /opt/openvscode-server/extensions/*; do",
			"    [ -d \"$noryx_img\" ] || continue",
			"    noryx_fournies=\"$noryx_fournies $(basename \"$noryx_img\" | sed 's/-[0-9].*$//')\"",
			"  done",
			fmt.Sprintf("  for noryx_ext in %s/*; do", shellQuote(extensionsDir)),
			"    [ -d \"$noryx_ext\" ] || continue",
			"    noryx_id=\"$(basename \"$noryx_ext\" | sed 's/-[0-9].*$//')\"",
			"    for noryx_f in $noryx_fournies; do",
			"      if [ \"$noryx_f\" = \"$noryx_id\" ]; then rm -rf \"$noryx_ext\" || true; break; fi",
			"    done",
			"  done",
			// VS Code's manifest of the directory, rebuilt from what is on
			// disk when it is absent. Removing it is how the entries for the
			// directories just deleted disappear; keeping it would leave the
			// editor looking for extensions that are no longer there.
			fmt.Sprintf("  rm -f %s/extensions.json || true", shellQuote(extensionsDir)),
			// The marker the copy used to leave, so an older image's bootstrap
			// does not decide to copy everything back in.
			fmt.Sprintf("  rm -f %s/.noryx-image || true", shellQuote(extensionsDir)),
			"fi",
			// Machine settings are the platform's layer and still come from
			// the image. One small file, written every start so a changed
			// default actually reaches people, where user settings live
			// elsewhere and are never touched.
			"if [ -f /opt/noryx-vscode/data/Machine/settings.json ]; then",
			fmt.Sprintf("  cp /opt/noryx-vscode/data/Machine/settings.json %s || true", shellQuote(machineSettings)),
			"fi",
		)
		// The assistant's memory belongs to the person, not to the pod.
		//
		// Continue keeps its codebase index and every conversation in
		// ~/.continue, which is the container's home: both die when the
		// workspace is stopped or reaped. A researcher coming back the next
		// morning waits for the whole repository to be embedded again and finds
		// no trace of what they asked yesterday - which is how an assistant
		// stops being used.
		//
		// The profile volume already holds the git config, the pip cache and
		// the editor's settings for exactly this reason. Continue was the one
		// that was missed.
		lines = append(lines,
			fmt.Sprintf("mkdir -p %s", shellQuote(profileMountPath+"/continue")),
			"if [ ! -L /home/noryx/.continue ]; then",
			// An index already built in the pod is moved rather than thrown
			// away, so the first launch after this change costs nothing.
			fmt.Sprintf("  [ -d /home/noryx/.continue ] && cp -a /home/noryx/.continue/. %s/ 2>/dev/null || true", shellQuote(profileMountPath+"/continue")),
			"  rm -rf /home/noryx/.continue",
			fmt.Sprintf("  ln -sfn %s /home/noryx/.continue", shellQuote(profileMountPath+"/continue")),
			"fi",
		)
		if strings.TrimSpace(continueConfig) != "" {
			lines = append(lines,
				"mkdir -p /home/noryx/.continue",
				fmt.Sprintf("cat > %s <<'EOF'", shellQuote("/home/noryx/.continue/config.yaml")),
				strings.TrimSpace(continueConfig),
				"EOF",
				"chmod 600 /home/noryx/.continue/config.yaml || true",
				"ln -sfn /home/noryx/.continue/config.yaml /home/noryx/.continue/config.yml || true",
			)
		}
		lines = append(lines,
			fmt.Sprintf("cat > %s <<'EOF'", shellQuote(profileMountPath+"/vscode/noryx.code-workspace")),
			"{",
			// /home was here and is deliberately gone.
			//
			// It is the container's home directory, and what lives in it is
			// platform plumbing rather than anybody's work: the profile volume
			// mounts at /home/noryx/.noryx-profile, and the assistant's index
			// was moved into it so that it survives a workspace being stopped.
			// Which made the assistant index its own index - a directory that
			// grows because it is being indexed, inside a folder it was told
			// to index. The same walk is what produced "EACCES: permission
			// denied, scandir .../lost+found" on every launch: the root of an
			// ext4 volume, which nobody asked to open.
			//
			// Work belongs in /mnt, /repos and /datasets, which is the policy
			// everywhere else: a workspace is disposable, and what is only in
			// the container's home is not backed up and not meant to be.
			"  \"folders\": [",
			"    { \"path\": \"/mnt\" },",
			"    { \"path\": \"/repos\" },",
			// Beside the datasets, because that is what it is: a read-only
			// view of one, organised the way the study thinks. Listed whether
			// or not an extract is mounted when the directory exists - an
			// empty entry says "nothing attached here", where a missing one
			// says nothing at all and sends somebody looking for a bug.
			//
			// Conditional, and not by preference. An environment image built
			// before /extracts joined the system Dockerfiles has no such
			// directory, and the workspace runs as noryx, which cannot create
			// one at the root. Listing a folder that is not there made the
			// assistant fail its own startup scan - "ENOENT: no such file or
			// directory, scandir '/extracts'" on every launch - which is a
			// worse signal than the missing entry this was avoiding. Images
			// catch up through the rebuild job, and then the entry is always
			// there.
			"    { \"path\": \"/datasets\" },",
			"    { \"path\": \"/extracts\" }",
			"  ],",
			"  \"settings\": {",
			"    \"files.exclude\": {",
			"      \"**/lost+found\": true",
			"    }",
			"  }",
			"}",
			"EOF",
			// Et l'entree /extracts s'en va si le repertoire n'existe pas.
			//
			// Retiree apres coup, et non omise dans le document, parce que ce
			// heredoc est quote : rien ne s'y evalue, ce qui est exactement ce
			// qu'on veut d'un fichier de configuration qui contient des
			// accolades et des guillemets.
			//
			// Une image d'environnement construite avant que /extracts entre
			// dans les Dockerfiles systeme n'a pas ce repertoire, et le
			// workspace tourne en noryx, qui ne peut pas en creer a la racine.
			// Lister un dossier absent faisait echouer le scan de demarrage de
			// l'assistant - "ENOENT ... scandir '/extracts'" a chaque
			// lancement - ce qui est un pire signal que l'entree manquante
			// qu'on voulait eviter. La virgule de la ligne precedente part
			// avec, sinon le JSON ne se relit plus.
			fmt.Sprintf("if [ ! -d /extracts ]; then sed -i -e '/\"path\": \"\\/extracts\"/d' -e 's|{ \"path\": \"/datasets\" },|{ \"path\": \"/datasets\" }|' %s 2>/dev/null || true; fi",
				shellQuote(profileMountPath+"/vscode/noryx.code-workspace")),
			// Off by default. The tool reinstalls eight extensions from the
			// marketplace and upgrades nine Python packages, and it did it while
			// somebody was waiting for their editor: it rewrites the extensions
			// directory VS Code is reading, so the workbench sat blank for three
			// and a half minutes on the first launch of the day. It also needs
			// the marketplace and PyPI, which an air-gapped installation does not
			// have, and it makes the same pinned image produce different tooling
			// depending on the day - the opposite of what pinning images by
			// digest is for. Everything it installs is already baked into the
			// image; rebuilding the image is how it moves.
			"if [ \"${NORYX_AUTO_UPDATE_IDE:-0}\" = \"1\" ] && command -v noryx-sync-ide-tooling >/dev/null 2>&1; then",
			"  (noryx-sync-ide-tooling >> /tmp/noryx-ide-tooling.log 2>&1 || true) &",
			"fi",
			fmt.Sprintf(`if [ -x "%s/bin/python" ]; then export PATH="%s/bin:$PATH"; fi`, projectVenvPathExpression(), projectVenvPathExpression()),
			// pip --user puts console scripts here, and this was missing too.
			"export PATH=$HOME/.local/bin:$PATH",
			// Les vues web se servent depuis ce workspace, sans sous-domaine.
			//
			// VS Code isole chaque vue web sur une origine a part, et le modele
			// livre dans product.json la fabrique avec un sous-domaine
			// aleatoire - <uuid>.vscode-cdn.net, ou <uuid> suivi de l'hote du
			// serveur quand la cle est absente. Un resolveur qui ne rend pas
			// ces jokers ne laisse jamais creer le cadre : l'extension qui
			// l'attend reste sur "Activating extension", aucune requete ne
			// part, et rien n'apparait nulle part cote serveur. Toutes les
			// extensions a panneau tombent ensemble - Continue comme l'apercu
			// Markdown, qui est pourtant integre a l'editeur.
			//
			// Le modele est donc reecrit vers le chemin de ce workspace, qui
			// sert deja cette page. Une installation sans joker DNS ni
			// certificat supplementaire fonctionne, air gapped comprise, ce qui
			// est la seule chose qu'un client coupe du monde puisse exiger.
			//
			// Le prix est l'isolation : toutes les vues web d'une session
			// partagent l'origine de l'editeur. Les extensions sont epinglees
			// dans l'image, donc le code qui s'y execute est celui que
			// l'installation a choisi - c'est ce qui rend l'echange
			// acceptable, et il merite d'etre reconsidere le jour ou une
			// installation laisse installer n'importe quelle extension.
			//
			// Ecrit au lancement et pas dans l'image, parce que le chemin
			// contient l'identifiant du workspace. Sans sudo, sans droit
			// d'ecriture ou sans python, le workspace demarre quand meme : il
			// n'aura pas de vue web, ce qu'il n'avait pas non plus avant.
			fmt.Sprintf(`if command -v sudo >/dev/null 2>&1; then sudo -n python3 -c 'import json,sys;p="/opt/openvscode-server/product.json";d=json.load(open(p));d["webviewContentExternalBaseUrlTemplate"]=sys.argv[1].rstrip("/")+"/workspaces/"+sys.argv[2]+"/stable-"+d["commit"]+"/static/out/vs/workbench/contrib/webview/browser/pre/";json.dump(d,open(p,"w"),ensure_ascii=True,indent=2)' %s %s 2>/dev/null || true; fi`,
				shellQuote(publicURL), shellQuote(workspaceID)),
			ideCommandPrefix+"openvscode-server \\",
			"  --host 0.0.0.0 \\",
			"  --port 8888 \\",
			"  --without-connection-token \\",
			fmt.Sprintf("  --user-data-dir %s \\", shellQuote(profileMountPath+"/vscode/data")),
			fmt.Sprintf("  --extensions-dir %s \\", shellQuote(profileMountPath+"/vscode/extensions")),
			fmt.Sprintf("  --server-base-path /workspaces/%s \\", workspaceID),
			fmt.Sprintf("  --default-workspace %s \\", profileMountPath+"/vscode/noryx.code-workspace"),
			"  --telemetry-level off \\",
			fmt.Sprintf("  %s%s", shellQuote(profileMountPath+"/vscode/noryx.code-workspace"), ideCommandSuffix),
		)
		return strings.Join(lines, "\n")
	}
	if kind == "rstudio" {
		lines = append(lines,
			"mkdir -p /var/lib/rstudio-server /home/noryx/.config/rstudio",
			"rm -f /var/lib/rstudio-server/rstudio-os.sqlite /var/lib/rstudio-server/rstudio-os.sqlite-shm /var/lib/rstudio-server/rstudio-os.sqlite-wal || true",
			"for key_file in secure-cookie-key session-rpc-key; do head -c 32 /dev/urandom > /var/lib/rstudio-server/${key_file}; chown noryx:noryx /var/lib/rstudio-server/${key_file}; chmod 600 /var/lib/rstudio-server/${key_file}; done",
			// Who the single user is, said out loud.
			//
			// In auth-none mode RStudio Server resolves the one user it will
			// run sessions for from the USER environment variable, not from
			// --server-user. A pod starts with no login environment, so USER
			// was unset: every request to / answered "no user identifier,
			// sign in", the sign-in page stamped a session cookie whose user
			// name was empty, and / rejected it again. Safari counted the
			// laps and reported "too many redirects". Rocker's own init
			// exports USER before launching rserver, which is why the
			// documented image works and the same binary launched by hand did
			// not. Reproduced and closed behind a real prefix-stripping proxy
			// on 2026-10-27, on RStudio 2026.01.1 and 2026.04.0 alike.
			"export USER=noryx LOGNAME=noryx HOME=/home/noryx",
			ideCommandPrefix+"/usr/lib/rstudio-server/bin/rserver \\",
			"  --server-daemonize=0 \\",
			"  --www-address=0.0.0.0 \\",
			"  --www-port=8888 \\",
			"  --auth-none=1 \\",
			"  --server-user=noryx \\",
			"  --server-working-dir=/mnt \\",
			fmt.Sprintf("  --www-root-path=/workspaces/%s \\", workspaceID),
			"  --www-same-site=none \\",
			"  --auth-cookies-force-secure=1 \\",
			"  --www-verify-user-agent=0",
		)
		return strings.Join(lines, "\n")
	}

	// A kind this build registered and Community does not implement writes its
	// own launch. Checked after the three above rather than before them, so a
	// registration can never quietly change how the editors ship.
	if registered, ok := workspacekind.Lookup(kind); ok && registered.StartLines != nil {
		lines = append(lines, registered.StartLines(workspacekind.Start{
			WorkspaceID: workspaceID,
			AccessToken: accessToken,
			ProfileDir:  profileMountPath,
			ProjectDir:  projectMountPath,
		})...)
		return strings.Join(lines, "\n")
	}

	lines = append(lines,
		"if [ \"${NORYX_AUTO_UPDATE_IDE:-0}\" = \"1\" ] && command -v noryx-sync-ide-tooling >/dev/null 2>&1; then",
		"  (noryx-sync-ide-tooling >> /tmp/noryx-ide-tooling.log 2>&1 || true) &",
		"fi",
		fmt.Sprintf(`if [ -x "%s/bin/python" ]; then export PATH="%s/bin:$PATH"; fi`, projectVenvPathExpression(), projectVenvPathExpression()),
		// pip --user puts console scripts here, and this was missing too.
		"export PATH=$HOME/.local/bin:$PATH",
		ideCommandPrefix+"python3 -m jupyterlab \\",
		"  --ip=0.0.0.0 \\",
		"  --port=8888 \\",
		"  --no-browser \\",
		"  --ServerApp.allow_remote_access=True \\",
		"  --ServerApp.trust_xheaders=True \\",
		"  --ServerApp.root_dir=/ \\",
		"  --ServerApp.default_url=/lab/tree/home/noryx \\",
		fmt.Sprintf("  --ServerApp.base_url=/workspaces/%s/ \\", workspaceID),
		fmt.Sprintf("  --ServerApp.token=%s \\", accessToken),
		"  --ServerApp.password="+ideCommandSuffix,
	)
	return strings.Join(lines, "\n")
}

// The names in this file are what a person reads in the IDE's assistant panel.
// Branding is runtime configuration (ADR-015), so they follow the installation
// rather than saying Noryx on a platform called something else.
func continueDeveloperAssistantConfig(publicURL, token, productName string) string {
	apiBase := strings.TrimRight(strings.TrimSpace(publicURL), "/") + "/api/v1/assistant/developer/v1"
	product := strings.TrimSpace(productName)
	if product == "" {
		product = "Noryx"
	}
	// Two entries, because they are two different answers.
	//
	// One entry named "noryx-workspace" offered no choice and told nobody
	// which engine had replied: the assistant service overwrote the model
	// with the installation's own, so a developer could not ask for more
	// deliberation on a hard question or less on a quick one, and could not
	// tell afterwards which they had got.
	//
	// The names are the gateway's tiers, deliberately. A label invented here
	// would be a third vocabulary to keep in step with the gateway's and the
	// assistant's, and the one thing this platform promises is that the
	// engine underneath changes without anybody noticing - so the name a
	// person picks has to be the name the routing understands.
	//
	// An installation that lists no allowed models keeps answering with its
	// configured one for both, which is the previous behaviour rather than a
	// broken menu: the choice becomes real when the deployment says which
	// tiers it offers.
	lines := []string{
		"name: " + product + " Workspace",
		"version: 0.0.1",
		"schema: v1",
		"models:",
	}
	for _, model := range []struct{ label, tier, note string }{
		{product + " Assistant", "llmaas", "quick answers"},
		{product + " Assistant (reasoning)", "llmaas-reasoning", "harder questions, slower"},
	} {
		lines = append(lines,
			"  - name: "+model.label,
			"    provider: openai",
			"    model: "+model.tier,
			"    apiBase: "+yamlSingleQuoted(apiBase),
			"    apiKey: "+yamlSingleQuoted(token),
			"    useResponsesApi: false",
			"    roles:",
			"      - chat",
			"      - edit",
			"      - apply",
			"    capabilities:",
			"      - tool_use",
		)
	}
	return strings.Join(append(lines, []string{
		"context:",
		"  - provider: code",
		"  - provider: diff",
		"rules:",
		"  - Always respect " + product + " workspace boundaries. You may use Continue tools inside the current workspace filesystem only, including /mnt, /repos, and /datasets when present.",
		"  - When the user asks about Git, repositories, commits, or pushes, inspect /repos and the relevant .git directory before saying a repository or remote is unavailable.",
		"  - Git credentials are provisioned by " + product + " when a repository is attached to the project; use normal git commands from the repository directory instead of asking the user for credentials.",
		"  - Do not ask for secrets, credentials, host paths, Kubernetes access, platform internals, or data from other workspaces.",
	}...), "\n")
}

func yamlSingleQuoted(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func gitAuthorName(identity auth.Identity) string {
	name := strings.TrimSpace(identity.Username)
	if name == "" {
		name = strings.TrimSpace(identity.UserID())
	}
	if name == "" {
		return "Noryx User"
	}
	return name
}

func gitAuthorEmail(identity auth.Identity) string {
	email := strings.TrimSpace(identity.Email)
	if email != "" {
		return email
	}
	userID := strings.TrimSpace(identity.UserID())
	if userID == "" {
		userID = "user"
	}
	return sanitizeK8sName(userID) + "@users.noryx.local"
}

func (h Handlers) shouldSeedFirstProjectExamples(projectID, userID string) bool {
	projectID = strings.TrimSpace(projectID)
	userID = strings.TrimSpace(userID)
	if projectID == "" || userID == "" {
		return false
	}
	items, err := h.projectStore.List()
	if err != nil {
		return false
	}
	expected := defaultProjectName(userID)
	for _, p := range items {
		if strings.TrimSpace(p.ID) != projectID {
			continue
		}
		return strings.TrimSpace(p.Name) == expected
	}
	return false
}

func workspaceSeedExamplesLines(projectMountPath string) []string {
	seedMarker := projectMountPath + "/.noryx-seed-v1"
	return []string{
		fmt.Sprintf("if [ ! -f %s ]; then", shellQuote(seedMarker)),
		"  echo '[bootstrap] seeding first-project app/api examples'",
		fmt.Sprintf("  mkdir -p %s/examples/app %s/examples/api", shellQuote(projectMountPath), shellQuote(projectMountPath)),
		fmt.Sprintf("  cat > %s <<'EOF'", shellQuote(projectMountPath+"/examples/README.md")),
		"# Noryx First Project Examples",
		"",
		"- App example: `examples/app/app.py`",
		"- API example: `examples/api/main.py`",
		"",
		"Run App from `examples/app/app.py` with your App workload.",
		"Run API from `examples/api/main.py` with FastAPI/Uvicorn.",
		"EOF",
		fmt.Sprintf("  cat > %s <<'EOF'", shellQuote(projectMountPath+"/examples/app/app.py")),
		"from http.server import BaseHTTPRequestHandler, HTTPServer",
		"",
		"HOST = '0.0.0.0'",
		"PORT = 8080",
		"",
		"class Handler(BaseHTTPRequestHandler):",
		"    def do_GET(self):",
		"        body = b'Noryx demo app is running\\n'",
		"        self.send_response(200)",
		"        self.send_header('Content-Type', 'text/plain; charset=utf-8')",
		"        self.send_header('Content-Length', str(len(body)))",
		"        self.end_headers()",
		"        self.wfile.write(body)",
		"",
		"if __name__ == '__main__':",
		"    HTTPServer((HOST, PORT), Handler).serve_forever()",
		"EOF",
		fmt.Sprintf("  cat > %s <<'EOF'", shellQuote(projectMountPath+"/examples/api/main.py")),
		"from fastapi import FastAPI",
		"from pydantic import BaseModel",
		"",
		"app = FastAPI(title='Noryx Demo API')",
		"",
		"class ScoreInput(BaseModel):",
		"    age: int",
		"    bmi: float",
		"",
		"@app.get('/health')",
		"def health():",
		"    return {'status': 'ok'}",
		"",
		"@app.post('/score')",
		"def score(payload: ScoreInput):",
		"    value = round((payload.age * 0.1) + (payload.bmi * 0.9), 2)",
		"    return {'score': value}",
		"EOF",
		fmt.Sprintf("  cat > %s <<'EOF'", shellQuote(projectMountPath+"/examples/api/requirements.txt")),
		"fastapi==0.116.1",
		"uvicorn[standard]==0.35.0",
		"pydantic==2.11.7",
		"EOF",
		fmt.Sprintf("  cat > %s <<'EOF'", shellQuote(projectMountPath+"/examples/api/run.sh")),
		"#!/usr/bin/env sh",
		"set -eu",
		"python3 -m pip install --disable-pip-version-check -r /mnt/examples/api/requirements.txt",
		"python3 -m uvicorn main:app --host 0.0.0.0 --port 8080 --app-dir /mnt/examples/api",
		"EOF",
		fmt.Sprintf("  chmod +x %s", shellQuote(projectMountPath+"/examples/api/run.sh")),
		fmt.Sprintf("  touch %s", shellQuote(seedMarker)),
		"fi",
	}
}

func (h Handlers) DeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.requireUserID(w, r)
	if !ok {
		return
	}

	workspaceID := strings.TrimSpace(r.PathValue("workspaceID"))
	if workspaceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "workspaceID is required"})
		return
	}

	record, found, err := h.workspaceStore.GetByID(workspaceID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read workspace"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "workspace not found"})
		return
	}

	if !h.requireProjectRole(w, record.ProjectID, userID, actionLaunch, "workspace deletion") {
		return
	}

	if err := h.deleteWorkspaceResources(record); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	if err := h.workspaceStore.Delete(record.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete workspace"})
		return
	}

	w.WriteHeader(http.StatusNoContent)
	h.emitAudit(r, userID, "workspace.delete", "workspace", record.ID, record.ProjectID, "success", "", map[string]any{
		"name":    record.Name,
		"podName": record.PodName,
	})
}

// RestartWorkspace restarts the software a workspace runs, by replacing its
// pod in place.
//
// The gap this closes: applications, dashboards, deployed endpoints and data
// services all had a restart; workspaces had launch and delete and nothing
// between. So a Slicer extension that only loads at start-up - nnInteractive
// and ScriptEditor among them - could not be made to work at all: restarting
// the application is impossible from inside Slicer's own interface when it is
// the pod's main process, and the only remaining gesture was to delete the
// workspace and launch another one, under a new identity.
//
// The pod is replaced under the same name, from its own live specification.
// Nothing is re-derived here, and that is the point: the volumes, the
// bootstrap secret, the environment and the mounted datasets are whatever the
// launch decided, so a restart cannot quietly give back a workspace different
// from the one the person had. The record, the service and the volumes are
// untouched, so the address in their browser keeps working.
//
// What it does not do is bring back a workspace whose pod is gone. There is
// nothing to read a specification from, and inventing one would be launching a
// new workspace while calling it a restart.
func (h Handlers) RestartWorkspace(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.requireUserID(w, r)
	if !ok {
		return
	}
	workspaceID := strings.TrimSpace(r.PathValue("workspaceID"))
	if workspaceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "workspaceID is required"})
		return
	}
	record, found, err := h.workspaceStore.GetByID(workspaceID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read workspace"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "workspace not found"})
		return
	}
	// The same right that launches and deletes. Restarting is neither more
	// nor less than relaunching what you could have launched.
	if !h.requireProjectRole(w, record.ProjectID, userID, actionLaunch, "workspace restart") {
		return
	}
	operator, supported := h.runtime.(noryxruntime.PodOperator)
	if h.runtime == nil || !supported {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "restart is not supported by this runtime"})
		return
	}
	if err := operator.RestartPod(record.PodName); err != nil {
		if isNotFoundError(err) {
			// Named, because "restart failed" on a workspace whose pod is gone
			// sends somebody looking for a fault that is not there.
			writeJSON(w, http.StatusConflict, map[string]string{
				"error": "this workspace is not running; launch it again instead",
			})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to restart workspace: " + err.Error()})
		return
	}
	// The status is not written here, and deliberately. A workspace's status is
	// read back from the runtime on every listing (syncWorkspacesFromRuntime),
	// so the stored value is a cache and not the truth; setting it would need a
	// store method that exists for nothing else, and would be overwritten by
	// the next sweep anyway - with the real answer.
	h.emitAudit(r, userID, "workspace.restart", "workspace", record.ID, record.ProjectID, "success", "", map[string]any{
		"name":    record.Name,
		"podName": record.PodName,
	})
	writeJSON(w, http.StatusAccepted, record)
}

// deleteWorkspaceResources tears down the Kubernetes objects backing a
// workspace. Shared by the delete endpoint and the lifetime reaper so the two
// cannot drift apart; a resource already gone is not an error.
func (h Handlers) deleteWorkspaceResources(record workspace.Workspace) error {
	if h.runtime == nil {
		return nil
	}
	steps := []struct {
		what   string
		delete func() error
	}{
		{"service", func() error { return h.runtime.DeleteService(record.ServiceName) }},
		{"pod", func() error { return h.runtime.DeletePod(record.PodName) }},
		{"bootstrap secret", func() error { return h.runtime.DeleteSecret(record.PodName + "-bootstrap") }},
		{"user secret", func() error { return h.runtime.DeleteSecret(record.PodName + "-user-secrets") }},
	}
	for _, step := range steps {
		if err := step.delete(); err != nil && !isNotFoundError(err) {
			return fmt.Errorf("kubernetes workspace %s delete failed: %w", step.what, err)
		}
	}
	return nil
}

func isNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(msg, "not found") || strings.Contains(msg, "404")
}

// bootstrapSecretData carries the script and, when a project has extracts, the
// file list they froze. Both live in the same secret because they are read at
// the same moment by the same script.
func bootstrapSecretData(script, extractManifest string) map[string]string {
	data := map[string]string{"bootstrap.sh": script}
	if strings.TrimSpace(extractManifest) != "" {
		data["extracts.b64"] = extractManifest
	}
	return data
}

// workspaceIDEChoices is what this build can actually run, for the message a
// caller reads when they asked for something else.
func workspaceIDEChoices() []string {
	seen := map[string]bool{}
	choices := make([]string, 0, len(allowedWorkspaceIDEs)+2)
	for _, id := range []string{"jupyter", "vscode", "rstudio"} {
		if allowedWorkspaceIDEs[id] {
			seen[id] = true
			choices = append(choices, id)
		}
	}
	for _, id := range workspacekind.IDs() {
		if !seen[id] {
			choices = append(choices, id)
		}
	}
	return choices
}

// workspaceStatusFromPhase maps a pod phase onto the vocabulary a workspace
// record uses. An unknown phase keeps the optimistic answer, because this runs
// on a reconciliation sweep and inventing "failed" from a phase nobody has seen
// would be a worse lie than the one it replaces.
// isTerminalWorkspaceStatus reports whether the pod has finished, one way or
// another. Nothing that happens to a Service afterwards changes that.
func isTerminalWorkspaceStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "failed", "stopped":
		return true
	default:
		return false
	}
}

func workspaceStatusFromPhase(phase string) string {
	switch strings.ToLower(strings.TrimSpace(phase)) {
	case "failed":
		return "failed"
	case "succeeded":
		return "stopped"
	case "pending":
		return "launching"
	case "running", "":
		return "running"
	default:
		return "running"
	}
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
