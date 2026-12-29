package handlers

import (
	"net/http"
	"strings"
	"time"
)

// What a project still holds, before anybody is allowed to delete it.
//
// Deleting a project used to remove its workspaces and stop there. Apps and
// jobs were left where they were, and an app is deliberately never reaped:
// nothing stops one, so an app whose project has gone keeps running against a
// project identifier that resolves to nothing. It costs a card, serves an
// endpoint, and appears on no screen, because every screen finds it through
// the project it no longer has.
//
// Neither cluster carries such an orphan today, checked before this was
// written. That is luck rather than design - nobody has yet deleted a project
// that had one - and it is the kind of luck that ends quietly.
//
// So the inventory is taken first and the refusal lists it. A person deleting
// a project is deciding to destroy what is inside it, and they cannot decide
// that about things nobody showed them.

type projectWorkloadItem struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status,omitempty"`
}

type projectInventory struct {
	Items []projectWorkloadItem `json:"items"`
	// Running is how many are consuming something right now. It is the figure
	// that belongs in a warning: ten stopped workspaces and one running app
	// are not the same situation.
	Running int `json:"running"`
}

func (h Handlers) projectWorkloads(projectID string) projectInventory {
	inventory := projectInventory{Items: []projectWorkloadItem{}}
	add := func(kind, id, name, status string) {
		inventory.Items = append(inventory.Items, projectWorkloadItem{
			Kind: kind, ID: id, Name: firstNonEmpty(name, id), Status: status,
		})
		if isRunningStatus(status) {
			inventory.Running++
		}
	}

	if h.workspaceStore != nil {
		if items, err := h.workspaceStore.List(); err == nil {
			for _, item := range items {
				if item.ProjectID == projectID {
					add("workspace", item.ID, item.Name, item.Status)
				}
			}
		}
	}
	if h.appStore != nil {
		if items, err := h.appStore.List(); err == nil {
			for _, item := range items {
				if item.ProjectID == projectID {
					add("app", item.ID, item.Name, item.Status)
				}
			}
		}
	}
	if h.jobStore != nil {
		if items, err := h.jobStore.List(); err == nil {
			for _, item := range items {
				if item.ProjectID == projectID {
					add("job", item.ID, item.Name, item.Status)
				}
			}
		}
	}
	// Agents and workflows are standing instructions, not pods, but they are
	// workloads in the sense that matters here: one left behind by its
	// project kept its project identifier, appeared on no screen - every
	// screen finds an agent through its project - and was out of its owner's
	// reach. Three of them on the DC on 2026-10-19, after their project was
	// deleted from the interface. Listed so the person deleting sees them,
	// and deleted with the project when they confirm.
	if h.agentStore != nil {
		if items, err := h.agentStore.ListAll(); err == nil {
			for _, item := range items {
				if item.ProjectID == projectID {
					add("agent", item.ID, item.Name, standingStatus(item.Enabled, item.Schedule))
				}
			}
		}
	}
	if h.workflowStore != nil {
		if items, err := h.workflowStore.ListAll(); err == nil {
			for _, item := range items {
				if item.ProjectID == projectID {
					add("workflow", item.ID, item.Name, standingStatus(item.Enabled, item.Schedule))
				}
			}
		}
	}
	return inventory
}

// standingStatus words an agent's or workflow's state the way a pod's status
// is worded, so the same inventory can count it: one that will act on its
// own is running, one that is paused or waits for a hand is not.
func standingStatus(enabled bool, schedule string) string {
	if enabled && schedule != "manual" {
		return "scheduled"
	}
	return "stopped"
}

// detachProjectLinks removes what a project had attached, and nothing more.
//
// A catalogue object is linked to a project, never owned by one: an extract
// exists to be reused by several of them, which is the whole point of a link
// rather than an appartenance. So a deletion detaches, and the dataset, the
// ontology and the selection outlive the project that mounted them - ready
// to be attached somewhere else.
//
// The link rows carry a foreign key on the object and none on the project,
// so without this they survive the project and point at an identifier
// nothing resolves.
func (h Handlers) detachProjectLinks(projectID string) (int, error) {
	if h.projectResourceStore == nil {
		return 0, nil
	}
	detached := 0
	type pair struct {
		list   func(string) ([]string, error)
		detach func(string, string) error
	}
	for _, kind := range []pair{
		{h.projectResourceStore.ListProjectExtractIDs, h.projectResourceStore.DetachExtract},
		{h.projectResourceStore.ListProjectOntologyIDs, h.projectResourceStore.DetachOntology},
		{h.projectResourceStore.ListProjectDatasetIDs, h.projectResourceStore.DetachDataset},
		{h.projectResourceStore.ListProjectRepositoryIDs, h.projectResourceStore.DetachRepository},
		{h.projectResourceStore.ListProjectDatasourceIDs, h.projectResourceStore.DetachDatasource},
	} {
		ids, err := kind.list(projectID)
		if err != nil {
			return detached, err
		}
		for _, id := range ids {
			if err := kind.detach(projectID, id); err != nil {
				return detached, err
			}
			detached++
		}
	}
	return detached, nil
}

// deleteProjectAgents removes the agents and workflows a project held, with
// what each left behind, and reports how many went.
func (h Handlers) deleteProjectAgents(projectID string) (agents, workflows int, err error) {
	if h.agentStore != nil {
		items, listErr := h.agentStore.ListAll()
		if listErr != nil {
			return 0, 0, listErr
		}
		for _, item := range items {
			if item.ProjectID != projectID {
				continue
			}
			if err := h.agentStore.Delete(item.ID); err != nil {
				return agents, workflows, err
			}
			agents++
		}
	}
	if h.workflowStore != nil {
		items, listErr := h.workflowStore.ListAll()
		if listErr != nil {
			return agents, 0, listErr
		}
		for _, item := range items {
			if item.ProjectID != projectID {
				continue
			}
			if err := h.workflowStore.Delete(item.ID); err != nil {
				return agents, workflows, err
			}
			workflows++
		}
	}
	return agents, workflows, nil
}

// revokeProjectTokens ends the credentials that were scoped to the project.
//
// They are revoked and not deleted, for the reason the store gives: a token
// that vanishes leaves its owner wondering whether it existed and an auditor
// unable to say when access ended. But leaving them untouched was not the
// alternative - a token naming a project that no longer exists authenticates
// nobody and appears on no screen, and the nightly integrity check reported it
// as a dangling reference every night until somebody looked, which is how this
// was found.
func (h Handlers) revokeProjectTokens(projectID string, at time.Time) (int, error) {
	if h.apiTokenStore == nil {
		return 0, nil
	}
	items, err := h.apiTokenStore.ListAll()
	if err != nil {
		return 0, err
	}
	revoked := 0
	for _, item := range items {
		if item.ProjectID != projectID || item.RevokedAt != nil {
			continue
		}
		changed, err := h.apiTokenStore.Revoke(item.ID, item.UserID, at)
		if err != nil {
			return revoked, err
		}
		if changed {
			revoked++
		}
	}
	return revoked, nil
}

// isRunningStatus is deliberately generous about the words.
//
// Each kind names its states its own way, and a warning that undercounts is
// worse than one that overcounts: being told three things are running when one
// has just stopped costs a second look, while being told none are running when
// one is costs the thing.
func isRunningStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "stopped", "deleted", "failed", "succeeded", "completed", "terminated":
		return false
	}
	return true
}

// GetProjectWorkloads answers what deleting this project would destroy.
//
// Read by the confirmation screen before it asks anything, so the list and the
// refusal below agree about what is there.
func (h Handlers) GetProjectWorkloads(w http.ResponseWriter, r *http.Request) {
	callerID, ok := h.requireUserID(w, r)
	if !ok {
		return
	}
	projectID := strings.TrimSpace(r.PathValue("projectID"))
	if !h.requireProjectMember(w, projectID, callerID, "project workloads") {
		return
	}
	writeJSON(w, http.StatusOK, h.projectWorkloads(projectID))
}

// deleteProjectApps removes what an app leaves in the cluster, then its record.
//
// The same three objects the app screen removes, and in the same order: a
// service, a pod, and the secret holding whatever the app was given. Failures
// are tolerated individually because the goal is an empty project rather than
// a perfect sequence - an object already gone must not stop the one after it -
// but the record only goes once the cluster side has been attempted.
func (h Handlers) deleteProjectApps(projectID string) error {
	if h.appStore == nil {
		return nil
	}
	items, err := h.appStore.List()
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ProjectID != projectID {
			continue
		}
		if h.runtime != nil {
			_ = h.runtime.DeleteService(item.ServiceName)
			_ = h.runtime.DeletePod(item.PodName)
			_ = h.runtime.DeleteSecret(item.PodName + "-user-secrets")
		}
		if err := h.appStore.Delete(item.ID); err != nil {
			return err
		}
	}
	return nil
}

// deleteProjectJobs stops the cluster job, then forgets it.
func (h Handlers) deleteProjectJobs(projectID string) error {
	if h.jobStore == nil {
		return nil
	}
	items, err := h.jobStore.List()
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.ProjectID != projectID {
			continue
		}
		if h.runtime != nil {
			if err := h.runtime.DeleteJob(item.JobName); err != nil && !isNotFoundError(err) {
				return err
			}
		}
		if err := h.jobStore.Delete(item.ID); err != nil {
			return err
		}
	}
	return nil
}
