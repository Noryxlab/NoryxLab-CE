package handlers

import (
	"encoding/json"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/platformrole"
	"net/http"
	"strings"
	"time"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/access"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/project"
)

type createProjectRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// WorkspaceStorageSize is optional. Absent leaves the project's current
	// setting alone; an empty string sent explicitly cannot be distinguished
	// from absent in JSON, so "platform default" is expressed by the literal
	// value "default" rather than by emptiness.
	WorkspaceStorageSize string `json:"workspaceStorageSize"`
}

type setProjectOwnerRequest struct {
	OwnerType string `json:"ownerType"`
	OwnerID   string `json:"ownerId"`
}

func (h Handlers) ListProjects(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.requireUserID(w, r)
	if !ok {
		return
	}

	// Reconcile runtime workspaces first so recovered project IDs are visible
	// before the UI applies project-based filtering.
	h.syncWorkspacesFromRuntime(userID)

	items, err := h.listProjectsForUser(userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list projects"})
		return
	}

	for i := range items {
		items[i].CanManageOwner = h.isGlobalAdminUserID(userID) || h.projectOwnedBy(items[i], userID)
		role, _ := h.effectiveProjectRole(items[i].ID, userID)
		items[i].Role = string(role)
		items[i].CanManageMembers = items[i].CanManageOwner || actionManageMembers.permits(role)
	}
	if err := h.enrichProjectActivity(items); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load project activity"})
		return
	}
	h.nameProjectOwners(items)

	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h Handlers) listProjectsForUser(userID string) ([]project.Project, error) {
	projects, err := h.projectStore.List()
	if err != nil {
		return nil, err
	}
	// A platform administrator sees every project, and each one they are not a
	// member of says so. Without this, an administrator's own screen hid work
	// they were nonetheless responsible for.
	admin := h.isGlobalAdminUserID(userID)
	filtered := make([]project.Project, 0, len(projects))
	for _, item := range projects {
		member := h.hasProjectMembership(userID, item.ID)
		if !member && !admin {
			continue
		}
		item.AdminVisible = !member
		filtered = append(filtered, item)
	}
	return filtered, nil
}

func defaultProjectName(userID string) string {
	trimmed := strings.TrimSpace(userID)
	if trimmed == "" {
		return "My First Project"
	}
	return "My First Project - " + trimmed
}

func (h Handlers) CreateProject(w http.ResponseWriter, r *http.Request) {
	identity, userID, ok := h.requireUserIdentity(w, r)
	if !ok {
		return
	}
	// La matrice decide (ADR-049).
	if !h.requireCapability(w, identity, platformrole.CreateProject) {
		return
	}

	var req createProjectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON payload"})
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	req.Description = strings.TrimSpace(req.Description)
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}

	// One name, one project.
	//
	// Three people working on the same subject each created their own project
	// - and then spent two days adding permissions to reach data that sat in
	// somebody else's. Identical names will not catch every version of that
	// mistake; matching near-identical ones would invent false positives and
	// magic, which is worse. This catches the plain case and says so at the
	// moment it happens, rather than leaving a duplicate to be discovered by
	// whoever cannot find their data.
	if taken, err := h.projectNameTaken(req.Name); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to check the project name"})
		return
	} else if taken != "" {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "a project named " + taken + " already exists; join it rather than creating a second one",
		})
		return
	}

	p := project.NewOwned(userID, req.Name, req.Description)

	if err := h.projectStore.Create(p); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create project"})
		return
	}

	h.accessStore.SetRole(p.ID, userID, access.RoleAdmin)
	p.CanManageOwner = true

	h.emitAudit(r, userID, "project.create", "project", p.ID, p.ID, "success", "", map[string]any{
		"name": p.Name,
	})
	writeJSON(w, http.StatusCreated, p)
}

func (h Handlers) UpdateProjectMetadata(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.requireUserID(w, r)
	if !ok {
		return
	}
	item, found, err := h.projectByID(strings.TrimSpace(r.PathValue("projectID")))
	if err != nil || !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "project not found"})
		return
	}
	if !h.isGlobalAdminUserID(userID) && !h.projectOwnedBy(item, userID) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "project owner or global admin required"})
		return
	}
	var req createProjectRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid project metadata is required"})
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Description = strings.TrimSpace(req.Description)
	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}
	if err := h.projectStore.UpdateMetadata(item.ID, req.Name, req.Description); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to update project"})
		return
	}
	if requested := strings.TrimSpace(req.WorkspaceStorageSize); requested != "" {
		size := ""
		if !strings.EqualFold(requested, "default") {
			normalized, err := normalizeWorkspaceStorageSize(requested)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			size = normalized
		}
		if err := h.projectStore.UpdateWorkspaceStorageSize(item.ID, size); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to update project"})
			return
		}
		h.emitAudit(r, userID, "project.storage.update", "project", item.ID, "", "success", "", map[string]any{"workspaceStorageSize": size})
	}
	updated, _, _ := h.projectByID(item.ID)
	updated.CanManageOwner = true
	writeJSON(w, http.StatusOK, updated)
}

func (h Handlers) enrichProjectActivity(items []project.Project) error {
	apps, err := h.appStore.List()
	if err != nil {
		return err
	}
	jobs, err := h.jobStore.List()
	if err != nil {
		return err
	}
	workspaces, err := h.workspaceStore.List()
	if err != nil {
		return err
	}
	byID := make(map[string]*project.Project, len(items))
	for i := range items {
		items[i].LastActivityAt = items[i].UpdatedAt
		if items[i].LastActivityAt.IsZero() {
			items[i].LastActivityAt = items[i].CreatedAt
		}
		byID[items[i].ID] = &items[i]
	}
	for _, item := range apps {
		current := byID[item.ProjectID]
		if current == nil {
			continue
		}
		if item.Kind == "app" && projectStatusActive(item.Status) {
			current.RunningApps++
		}
		projectLatestActivity(current, item.CreatedAt)
	}
	for _, item := range jobs {
		current := byID[item.ProjectID]
		if current == nil {
			continue
		}
		if projectStatusActive(item.Status) {
			current.RunningJobs++
		}
		projectLatestActivity(current, item.CreatedAt)
		if item.CompletedAt != nil {
			projectLatestActivity(current, *item.CompletedAt)
		}
	}
	for _, item := range workspaces {
		current := byID[item.ProjectID]
		if current == nil {
			continue
		}
		if projectStatusActive(item.Status) {
			current.RunningWorkspaces++
		}
		projectLatestActivity(current, item.CreatedAt)
	}
	return nil
}

func projectStatusActive(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "submitted", "pending", "starting", "ready":
		return true
	default:
		return false
	}
}

func projectLatestActivity(item *project.Project, candidate time.Time) {
	if candidate.After(item.LastActivityAt) {
		item.LastActivityAt = candidate
	}
}

func (h Handlers) UpdateProjectOwner(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	item, found, err := h.projectByID(strings.TrimSpace(r.PathValue("projectID")))
	if err != nil || !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "project not found"})
		return
	}
	if !h.isGlobalAdmin(identity) && !h.projectOwnedBy(item, identity.UserID()) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "project owner or global admin required"})
		return
	}

	var req setProjectOwnerRequest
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
	if err := h.projectStore.UpdateOwner(item.ID, req.OwnerType, req.OwnerID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to update project owner"})
		return
	}
	// A project is not data, and the same rule holds: the former owner, a
	// person or a team, keeps a role to work with - contributor, written in
	// the members list - and an owning organization's members get what its
	// policy says, as a project role granted to the organization.
	h.settleOwnership(firstNonEmpty(item.OwnerType, "user"), item.OwnerID, req.OwnerType, req.OwnerID, "writer",
		func(subjectType, subjectID, role string) error {
			granted := access.RoleEditor
			if role == "reader" {
				granted = access.RoleViewer
			}
			switch subjectType {
			case "user":
				h.accessStore.SetRole(item.ID, subjectID, granted)
				return nil
			case "team":
				if h.teamStore == nil {
					return nil
				}
				return h.teamStore.SetProjectRole(item.ID, subjectID, granted)
			case "organization":
				return h.accessStore.SetOrganizationRole(item.ID, subjectID, granted)
			}
			return nil
		})
	h.emitAdvancedAudit(r, identity.UserID(), "project.owner.transfer", "project", item.ID, item.ID, "success", "", map[string]any{
		"previousOwnerType": item.OwnerType,
		"previousOwnerId":   item.OwnerID,
		"ownerType":         req.OwnerType,
		"ownerId":           req.OwnerID,
	})
	updated, _, _ := h.projectByID(item.ID)
	updated.CanManageOwner = true
	writeJSON(w, http.StatusOK, updated)
}

func (h Handlers) DeleteProject(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.requireUserID(w, r)
	if !ok {
		return
	}

	projectID := strings.TrimSpace(r.PathValue("projectID"))
	if projectID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "projectID is required"})
		return
	}

	exists, err := h.projectExists(projectID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to verify project"})
		return
	}
	if !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "project not found"})
		return
	}

	if !h.requireProjectRole(w, projectID, userID, actionManageMembers, "project deletion") {
		return
	}

	// Nothing is destroyed that was not shown first.
	//
	// This used to delete the project's workspaces silently and leave its apps
	// and jobs behind. Both halves were wrong. An app is deliberately never
	// reaped, so one whose project has gone keeps running against an
	// identifier that resolves to nothing - costing a card, serving an
	// endpoint, and appearing on no screen, because every screen finds it
	// through the project it no longer has. And a workspace somebody was using
	// disappeared without its owner having been told it existed.
	//
	// So the inventory is taken, and a project that still holds anything is
	// refused with the list. `force` is the caller saying they have read it.
	inventory := h.projectWorkloads(projectID)
	if len(inventory.Items) > 0 && !strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("force")), "true") {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "this project still holds workloads; delete them first, or repeat with force=true to destroy them with it",
			"code":  "project_not_empty",
			"items": inventory.Items, "running": inventory.Running,
		})
		return
	}

	if err := h.deleteProjectWorkspaces(projectID); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to delete project workloads: " + err.Error()})
		return
	}
	if err := h.deleteProjectApps(projectID); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to delete project applications: " + err.Error()})
		return
	}
	if err := h.deleteProjectJobs(projectID); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to delete project jobs: " + err.Error()})
		return
	}
	agents, workflows, err := h.deleteProjectAgents(projectID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete project agents: " + err.Error()})
		return
	}
	detached, err := h.detachProjectLinks(projectID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to detach what the project had attached: " + err.Error()})
		return
	}
	revokedTokens, err := h.revokeProjectTokens(projectID, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to revoke the project's tokens: " + err.Error()})
		return
	}

	if err := h.projectStore.DeleteProject(projectID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete project"})
		return
	}

	w.WriteHeader(http.StatusNoContent)
	// What went with it, counted. "The project was deleted" and "the project
	// and eleven running things were deleted" are different events and the
	// journal should be able to tell them apart.
	h.emitAudit(r, userID, "project.delete", "project", projectID, projectID, "success", "",
		map[string]any{"workloads": len(inventory.Items), "running": inventory.Running,
			"agents": agents, "workflows": workflows, "detached": detached,
			"revokedTokens": revokedTokens})
}

func (h Handlers) deleteProjectWorkspaces(projectID string) error {
	items, err := h.workspaceStore.List()
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ProjectID != projectID {
			continue
		}
		if h.runtime != nil {
			if err := h.runtime.DeleteService(item.ServiceName); err != nil {
				return err
			}
			if err := h.runtime.DeletePod(item.PodName); err != nil {
				return err
			}
		}
		if err := h.workspaceStore.Delete(item.ID); err != nil {
			return err
		}
	}
	if h.runtime != nil {
		projectFilesName := "project-files-" + sanitizeK8sName(projectID)
		for _, err := range []error{
			h.runtime.DeleteService(projectFilesName),
			h.runtime.DeletePod(projectFilesName),
			h.runtime.DeletePersistentVolumeClaim("project-" + sanitizeK8sName(projectID)),
		} {
			if err != nil && !isNotFoundError(err) {
				return err
			}
		}
	}
	return nil
}

// nameProjectOwners fills in what a screen shows for an owner.
//
// A user is stored by their username, which reads perfectly well. An
// organization is stored by its identifier, which reads as nothing at all, so
// the names are resolved here - once for the whole list rather than once per
// project, and silently, because a directory that cannot be reached is a
// reason to show the identifier and not a reason to fail the page.
func (h Handlers) nameProjectOwners(items []project.Project) {
	needsOrganization := false
	for _, item := range items {
		if strings.EqualFold(item.OwnerType, "organization") {
			needsOrganization = true
			break
		}
	}
	names := map[string]string{}
	if needsOrganization && h.keycloak != nil {
		if organizations, err := h.keycloak.ListOrganizations(); err == nil {
			for _, organization := range organizations {
				names[organization.ID] = organization.Name
			}
		}
	}
	for index := range items {
		if !strings.EqualFold(items[index].OwnerType, "organization") {
			items[index].OwnerName = items[index].OwnerID
			continue
		}
		if name, ok := names[items[index].OwnerID]; ok && strings.TrimSpace(name) != "" {
			items[index].OwnerName = name
			continue
		}
		items[index].OwnerName = items[index].OwnerID
	}
}

// projectNameTaken returns the existing project's name when one already uses
// it, compared without case or surrounding space so "Segmentation" and
// " segmentation " are the same name to a person and therefore to this.
//
// Platform-wide rather than per owner: the collision that matters is two
// people who should have been in one project, and they rarely share an owner.
func (h Handlers) projectNameTaken(name string) (string, error) {
	wanted := strings.ToLower(strings.TrimSpace(name))
	if wanted == "" {
		return "", nil
	}
	existing, err := h.projectStore.List()
	if err != nil {
		return "", err
	}
	for _, item := range existing {
		if strings.ToLower(strings.TrimSpace(item.Name)) == wanted {
			return item.Name, nil
		}
	}
	return "", nil
}
