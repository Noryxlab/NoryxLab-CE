package http

import (
	"net/http"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/config"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/http/handlers"
)

func NewServer(cfg config.Config, h handlers.Handlers) *http.Server {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /", GetHome)

	// An unknown /api path must not fall into the home page. `GET /` is the
	// catch-all, so before this a missing API route answered 200 with HTML:
	// alive in a browser, undebuggable from a client, and precisely what hid
	// the Enterprise routes going unregistered for a whole release. More
	// specific patterns still win, so every real route is unaffected.
	//
	// Scoped to GET because a bare "/api/" would be ambiguous against "GET /"
	// and the mux refuses to register it. An unknown POST therefore gets 405
	// rather than 404 - still an API-shaped answer, never the application.
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"no such endpoint"}` + "\n"))
	})
	mux.HandleFunc("GET /healthz", h.GetHealth)
	mux.HandleFunc("GET /api/v1/version", h.GetVersion)
	mux.HandleFunc("GET /api/v1/platform/overview", h.GetPlatformOverview)
	mux.HandleFunc("GET /api/v1/hardware-tiers", h.GetHardwareTiers)
	mux.HandleFunc("GET /api/v1/admin/smtp", h.GetSMTPSettings)
	mux.HandleFunc("PUT /api/v1/admin/smtp", h.UpdateSMTPSettings)
	mux.HandleFunc("POST /api/v1/admin/smtp/tests", h.TestSMTPSettings)
	mux.HandleFunc("GET /api/v1/admin/hardware-tiers", h.ListAdminHardwareTiers)
	mux.HandleFunc("POST /api/v1/admin/hardware-tiers", h.SaveHardwareTier)
	mux.HandleFunc("PUT /api/v1/admin/hardware-tiers/{tierID}", h.SaveHardwareTier)
	mux.HandleFunc("DELETE /api/v1/admin/hardware-tiers/{tierID}", h.DeleteHardwareTier)
	// Ce qu'une personne a depose pour dire qu'elle a ete formee a manipuler
	// de la donnee confidentielle. Rien ici ne refuse quoi que ce soit.
	mux.HandleFunc("GET /api/v1/user/attestations", h.ListMyAttestations)
	mux.HandleFunc("POST /api/v1/user/attestations", h.UploadAttestation)
	mux.HandleFunc("GET /api/v1/attestations/{attestationID}/document", h.DownloadAttestation)
	mux.HandleFunc("DELETE /api/v1/attestations/{attestationID}", h.DeleteAttestation)
	mux.HandleFunc("GET /api/v1/user/organizations", h.ListMyOrganizations)
	// Ou cette personne administre, ce que le jeton ne dit pas.
	mux.HandleFunc("GET /api/v1/user/administered-organizations", h.ListMyAdministeredOrganizations)
	// Ce que ce role peut creer (ADR-049) : l'interface demande, elle ne devine pas.
	mux.HandleFunc("GET /api/v1/user/capabilities", h.GetMyCapabilities)
	mux.HandleFunc("POST /api/v1/admin/datasets/regulated-copy-scan", h.RunRegulatedCopyScan)
	mux.HandleFunc("GET /api/v1/admin/platform-roles", h.ListPlatformRoles)
	mux.HandleFunc("PUT /api/v1/admin/platform-roles/{roleKey}", h.UpsertPlatformRole)
	mux.HandleFunc("DELETE /api/v1/admin/platform-roles/{roleKey}", h.DeletePlatformRole)
	mux.HandleFunc("GET /api/v1/admin/users/{userID}/platform-role", h.GetUserPlatformRole)
	mux.HandleFunc("PUT /api/v1/admin/users/{userID}/platform-role", h.SetUserPlatformRole)
	mux.HandleFunc("DELETE /api/v1/admin/users/{userID}/platform-role", h.ClearUserPlatformRole)
	mux.HandleFunc("GET /api/v1/user/teams", h.ListMyTeams)
	mux.HandleFunc("GET /api/v1/user/preferences", h.GetUserPreferences)
	mux.HandleFunc("GET /api/v1/organizations", h.ListAvailableOrganizations)
	mux.HandleFunc("PUT /api/v1/user/preferences", h.UpdateUserPreferences)
	mux.HandleFunc("GET /api/v1/search", h.Search)
	mux.HandleFunc("GET /api/v1/projects", h.ListProjects)
	mux.HandleFunc("GET /api/v1/projects/{projectID}", h.GetProject)
	mux.HandleFunc("POST /api/v1/projects", h.CreateProject)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}", h.UpdateProjectMetadata)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/workloads", h.GetProjectWorkloads)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}", h.DeleteProject)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/ownership", h.UpdateProjectOwner)
	// What a project may run at once, and what it is running now. The reading
	// is open to any member: somebody whose launch was refused needs to see
	// why without asking an administrator.
	mux.HandleFunc("GET /api/v1/projects/{projectID}/quota", h.GetProjectQuota)
	// What a project consumed. Open to its members for the same reason the
	// quota is: the people spending the capacity are the ones who can act on
	// the number.
	mux.HandleFunc("GET /api/v1/projects/{projectID}/usage", h.GetProjectUsage)
	mux.HandleFunc("GET /api/v1/admin/usage", h.GetPlatformUsage)
	mux.HandleFunc("GET /api/v1/admin/usage.csv", h.GetPlatformUsageCSV)
	mux.HandleFunc("PUT /api/v1/admin/projects/{projectID}/quota", h.SetProjectQuota)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/files", h.ProxyProjectFiles)
	mux.HandleFunc("POST /api/v1/projects/{projectID}/folders", h.ProxyProjectFiles)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/files/{path...}", h.ProxyProjectFiles)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/files/{path...}", h.ProxyProjectFiles)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}/files/{path...}", h.ProxyProjectFiles)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/members", h.ListProjectMembers)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/members/{userID}/role", h.SetProjectMemberRole)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}/members/{userID}", h.DeleteProjectMember)
	mux.HandleFunc("POST /api/v1/projects/{projectID}/invitations", h.InviteProjectMember)
	mux.HandleFunc("GET /api/v1/builds", h.ListBuilds)
	mux.HandleFunc("GET /api/v1/builds/{buildID}", h.GetBuild)
	mux.HandleFunc("POST /api/v1/builds", h.CreateBuild)
	mux.HandleFunc("DELETE /api/v1/builds/{buildID}", h.DeleteBuild)
	mux.HandleFunc("GET /api/v1/apps", h.ListApps)
	mux.HandleFunc("GET /api/v1/apps/{appID}", h.GetApp)
	mux.HandleFunc("POST /api/v1/apps", h.CreateApp)
	mux.HandleFunc("GET /api/v1/apps/{appID}/logs", h.GetAppLogs)
	mux.HandleFunc("GET /api/v1/apps/{appID}/usage", h.GetAppUsage)
	mux.HandleFunc("POST /api/v1/apps/{appID}/publish", h.PublishApp)
	mux.HandleFunc("GET /api/v1/apps/{appID}/revisions", h.ListAppRevisions)
	mux.HandleFunc("POST /api/v1/apps/{appID}/revisions/{revisionID}/rollback", h.RollbackAppRevision)
	mux.HandleFunc("POST /api/v1/apps/{appID}/restart", h.RestartApp)
	mux.HandleFunc("POST /api/v1/apps/{appID}/stop", h.StopApp)
	mux.HandleFunc("DELETE /api/v1/apps/{appID}", h.DeleteApp)
	mux.HandleFunc("PUT /api/v1/apps/{appID}/access", h.SetAppAccess)
	mux.HandleFunc("PUT /api/v1/apps/{appID}/owner", h.SetAppOwner)
	mux.HandleFunc("GET /api/v1/production/apps", h.ListProductionApps)
	// What the platform's AI services can do right now, for the indicator on
	// the home page: the assistant, the code assistant and the agents all
	// answer from one gateway and therefore share one state.
	mux.HandleFunc("GET /api/v1/ai-services/status", h.GetAIServicesStatus)
	// Credentials for the platform's own components, one per component rather
	// than one shared secret carrying every right.
	mux.HandleFunc("GET /api/v1/admin/component-tokens", h.ListComponentTokens)
	mux.HandleFunc("POST /api/v1/admin/component-tokens", h.CreateComponentToken)
	mux.HandleFunc("DELETE /api/v1/admin/component-tokens/{tokenID}", h.DeleteComponentToken)
	mux.HandleFunc("POST /api/v1/admin/component-tokens/{tokenID}/rotate", h.RotateComponentToken)

	// Service accounts: principals that are not people. Separate from the
	// component tokens above, which are the platform's own plumbing.
	mux.HandleFunc("GET /api/v1/admin/service-accounts", h.ListServiceAccounts)
	mux.HandleFunc("POST /api/v1/admin/service-accounts", h.CreateServiceAccount)
	mux.HandleFunc("POST /api/v1/admin/service-accounts/{username}/tokens", h.CreateServiceAccountToken)
	mux.HandleFunc("DELETE /api/v1/admin/service-accounts/{username}", h.DisableServiceAccount)
	mux.HandleFunc("GET /api/v1/dashboards", h.ListDashboards)
	mux.HandleFunc("POST /api/v1/dashboards", h.CreateDashboard)
	// The same lifecycle as an application: a dashboard is the same workload,
	// and having only create and delete meant one whose pod died could never be
	// brought back - only deleted and rebuilt under a new identity.
	mux.HandleFunc("GET /api/v1/dashboards/{dashboardID}/logs", h.GetAppLogs)
	mux.HandleFunc("POST /api/v1/dashboards/{dashboardID}/restart", h.RestartDashboard)
	mux.HandleFunc("POST /api/v1/dashboards/{dashboardID}/stop", h.StopApp)
	mux.HandleFunc("DELETE /api/v1/dashboards/{dashboardID}", h.DeleteDashboard)
	// An endpoint another system calls. Same workload as an application; what
	// differs is that nobody opens it in a browser, so the platform shows a
	// call example rather than a preview.
	mux.HandleFunc("GET /api/v1/apis", h.ListAPIs)
	mux.HandleFunc("POST /api/v1/apis", h.CreateAPI)
	mux.HandleFunc("GET /api/v1/apis/{apiID}/logs", h.GetAppLogs)
	mux.HandleFunc("POST /api/v1/apis/{apiID}/restart", h.RestartAPI)
	mux.HandleFunc("POST /api/v1/apis/{apiID}/stop", h.StopApp)
	mux.HandleFunc("DELETE /api/v1/apis/{apiID}", h.DeleteAPI)
	mux.HandleFunc("GET /api/v1/builds/{buildID}/dockerfile", h.GetBuildDockerfile)
	mux.HandleFunc("GET /api/v1/builds/{buildID}/logs", h.GetBuildLogs)
	mux.HandleFunc("GET /api/v1/environments", h.ListEnvironments)
	// A wildcard, because an environment's identifier carries the image
	// reference and therefore slashes: harbor.example.local/project/name. As a
	// single segment the router never matched it and answered 405 Method Not
	// Allowed - which is what somebody deleting an environment was told.
	mux.HandleFunc("DELETE /api/v1/environments/{environmentID...}", h.DeleteEnvironment)
	mux.HandleFunc("GET /api/v1/pods", h.ListPods)
	mux.HandleFunc("POST /api/v1/pods", h.LaunchPod)
	mux.HandleFunc("GET /api/v1/workspaces", h.ListWorkspaces)
	mux.HandleFunc("GET /api/v1/workspaces/{workspaceID}", h.GetWorkspace)
	mux.HandleFunc("POST /api/v1/workspaces", h.CreateWorkspace)
	mux.HandleFunc("DELETE /api/v1/workspaces/{workspaceID}", h.DeleteWorkspace)
	mux.HandleFunc("POST /api/v1/workspaces/{workspaceID}/restart", h.RestartWorkspace)
	// Where a workspace is in its start, and where it stopped if it stopped.
	mux.HandleFunc("GET /api/v1/workspaces/{workspaceID}/startup", h.GetWorkspaceStartup)
	mux.HandleFunc("GET /api/v1/jobs", h.ListJobs)
	mux.HandleFunc("GET /api/v1/jobs/{jobID}", h.GetJob)
	mux.HandleFunc("POST /api/v1/jobs", h.CreateJob)
	mux.HandleFunc("GET /api/v1/jobs/{jobID}/logs", h.GetJobLogs)
	mux.HandleFunc("POST /api/v1/jobs/{jobID}/rerun", h.RerunJob)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/flows", h.ListFlows)
	mux.HandleFunc("POST /api/v1/projects/{projectID}/flows", h.SaveFlow)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/flows/{flowID}", h.SaveFlow)
	mux.HandleFunc("POST /api/v1/flows/{flowID}/runs", h.StartFlowRun)
	mux.HandleFunc("GET /api/v1/flows/{flowID}/runs", h.ListFlowRuns)
	mux.HandleFunc("GET /api/v1/flow-runs/{runID}", h.GetFlowRun)
	mux.HandleFunc("POST /api/v1/datasets/{datasetID}/snapshots", h.TakeDatasetSnapshot)
	mux.HandleFunc("GET /api/v1/datasets/{datasetID}/snapshots", h.ListDatasetSnapshots)
	mux.HandleFunc("GET /api/v1/datasets/{datasetID}/snapshots/{snapshotID}/changes", h.CompareDatasetSnapshot)
	mux.HandleFunc("DELETE /api/v1/datasets/{datasetID}/snapshots/{snapshotID}", h.DeleteDatasetSnapshot)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/budget", h.GetProjectBudget)
	mux.HandleFunc("GET /api/v1/admin/budgets", h.ListBudgets)
	mux.HandleFunc("PUT /api/v1/admin/budgets/{projectID}", h.SetBudget)
	mux.HandleFunc("DELETE /api/v1/jobs/{jobID}", h.DeleteJob)
	mux.HandleFunc("GET /api/v1/cronjobs", h.ListCronJobs)
	mux.HandleFunc("POST /api/v1/cronjobs", h.CreateCronJob)
	mux.HandleFunc("DELETE /api/v1/cronjobs/{cronJobID}", h.DeleteCronJob)
	mux.HandleFunc("GET /api/v1/secrets", h.ListSecrets)
	mux.HandleFunc("POST /api/v1/secrets", h.UpsertSecret)
	mux.HandleFunc("GET /api/v1/secrets/{name}", h.GetSecret)
	mux.HandleFunc("DELETE /api/v1/secrets/{name}", h.DeleteSecret)
	// Le vocabulaire de cette installation pour la sensibilite de ses
	// donnees : tout ecran qui affiche un dataset en a besoin (ADR-061).
	mux.HandleFunc("GET /api/v1/classifications", h.ListClassifications)
	mux.HandleFunc("GET /api/v1/datasets", h.ListDatasets)
	mux.HandleFunc("GET /api/v1/datasets/{datasetID}", h.GetDataset)
	mux.HandleFunc("POST /api/v1/datasets", h.CreateDataset)
	mux.HandleFunc("PUT /api/v1/datasets/{datasetID}", h.UpdateDatasetMetadata)
	mux.HandleFunc("DELETE /api/v1/datasets/{datasetID}", h.DeleteDataset)
	mux.HandleFunc("GET /api/v1/datasets/{datasetID}/objects", h.ListDatasetObjects)
	// How big it is: nothing stores that, an object store only knows by being
	// listed, so it is measured on demand and remembered for a while.
	mux.HandleFunc("GET /api/v1/datasets/{datasetID}/usage", h.GetDatasetUsage)
	mux.HandleFunc("POST /api/v1/datasets/{datasetID}/folders", h.CreateDatasetFolder)
	// Bulk clinical imports are authorized here but the bytes go directly to
	// the configured object store through one short-lived presigned URL.
	mux.HandleFunc("POST /api/v1/datasets/{datasetID}/upload-url", h.CreateDatasetUploadURL)
	mux.HandleFunc("POST /api/v1/datasets/{datasetID}/upload-urls", h.CreateDatasetUploadURLs)
	mux.HandleFunc("POST /api/v1/datasets/{datasetID}/upload-complete", h.ConfirmDatasetUpload)
	mux.HandleFunc("POST /api/v1/datasets/{datasetID}/upload-completions", h.ConfirmDatasetUploads)
	mux.HandleFunc("GET /api/v1/datasets/{datasetID}/objects/{path...}", h.GetDatasetObject)
	mux.HandleFunc("PUT /api/v1/datasets/{datasetID}/objects/{path...}", h.PutDatasetObject)
	mux.HandleFunc("DELETE /api/v1/datasets/{datasetID}/objects/{path...}", h.DeleteDatasetObject)
	mux.HandleFunc("POST /api/v1/datasets/{datasetID}/rename", h.RenameDatasetObject)
	mux.HandleFunc("POST /api/v1/datasets/{datasetID}/download-url", h.CreateDatasetObjectDownloadURL)
	mux.HandleFunc("POST /api/v1/datasets/{datasetID}/download", h.DownloadDatasetObjects)
	mux.HandleFunc("GET /api/v1/datasets/{datasetID}/access", h.ListDatasetAccess)
	mux.HandleFunc("PUT /api/v1/datasets/{datasetID}/credentials", h.UpdateDatasetCredentials)
	mux.HandleFunc("PUT /api/v1/datasets/{datasetID}/ownership", h.UpdateDatasetOwner)
	mux.HandleFunc("PUT /api/v1/datasets/{datasetID}/access/{subjectType}/{subjectID}", h.SetDatasetAccess)
	mux.HandleFunc("DELETE /api/v1/datasets/{datasetID}/access/{subjectType}/{subjectID}", h.DeleteDatasetAccess)
	mux.HandleFunc("PUT /api/v1/datasets/{datasetID}/access/{userID}", h.SetDatasetAccess)
	mux.HandleFunc("DELETE /api/v1/datasets/{datasetID}/access/{userID}", h.DeleteDatasetAccess)
	mux.HandleFunc("GET /api/v1/datasources", h.ListDatasources)
	mux.HandleFunc("GET /api/v1/datasources/{datasourceID}", h.GetDatasource)
	mux.HandleFunc("GET /api/v1/datasource-definitions", h.ListDatasourceDefinitions)
	mux.HandleFunc("POST /api/v1/dataservices", h.CreateDataService)
	mux.HandleFunc("POST /api/v1/datasources", h.CreateDatasource)
	mux.HandleFunc("PUT /api/v1/datasources/{datasourceID}", h.UpdateDatasource)
	mux.HandleFunc("DELETE /api/v1/datasources/{datasourceID}", h.DeleteDatasource)
	mux.HandleFunc("POST /api/v1/datasources/{datasourceID}/validate", h.ValidateDatasource)
	mux.HandleFunc("GET /api/v1/datasources/{datasourceID}/logs", h.GetDataServiceLogs)
	mux.HandleFunc("POST /api/v1/datasources/{datasourceID}/restart", h.RestartDataService)
	mux.HandleFunc("GET /api/v1/repositories", h.ListRepositories)
	mux.HandleFunc("GET /api/v1/repositories/{repositoryID}", h.GetRepository)
	mux.HandleFunc("POST /api/v1/repositories", h.CreateRepository)
	mux.HandleFunc("PUT /api/v1/repositories/{repositoryID}", h.UpdateRepository)
	mux.HandleFunc("POST /api/v1/repositories/{repositoryID}/validate", h.ValidateRepository)
	mux.HandleFunc("DELETE /api/v1/repositories/{repositoryID}", h.DeleteRepository)
	mux.HandleFunc("GET /api/v1/ontologies", h.ListOntologies)
	mux.HandleFunc("GET /api/v1/ontologies/{ontologyID}", h.GetOntology)
	// An ontology describes a dataset and carries no project, so building one
	// needs no project either. The project route below still exists and still
	// attaches, because screens and clients use it.
	mux.HandleFunc("POST /api/v1/ontologies/scans", h.ScanOntology)
	// Whether an ontology still describes its source: it is a photograph, and
	// it was presented as a fact.
	mux.HandleFunc("GET /api/v1/ontologies/{ontologyID}/freshness", h.GetOntologyFreshness)
	mux.HandleFunc("GET /api/v1/ontologies/{ontologyID}/scans", h.GetOntologyScans)
	// Who the study covers, and who an extract would silently leave out.
	mux.HandleFunc("GET /api/v1/ontologies/{ontologyID}/completeness", h.GetOntologyCompleteness)
	// An extract: a named selection of files, frozen when it is declared, so the
	// same question asked next month still names the same study.
	mux.HandleFunc("POST /api/v1/ontologies/{ontologyID}/extracts", h.CreateExtract)
	mux.HandleFunc("GET /api/v1/ontologies/{ontologyID}/extracts", h.ListOntologyExtracts)
	mux.HandleFunc("GET /api/v1/extracts", h.ListExtracts)
	mux.HandleFunc("GET /api/v1/extracts/{extractID}", h.GetExtract)
	// Ou un objet du catalogue est monte. Le rattachement n'avait qu'un sens a
	// l'ecran : le projet listait ce qu'il montait, l'objet ne disait rien.
	mux.HandleFunc("GET /api/v1/datasets/{datasetID}/projects", h.ListDatasetProjects)
	// Comment lire les chemins de ce dataset. La regle etait compilee en dur,
	// donc la seconde etude a numeroter ses patients autrement demandait du Go.
	// Ce que supprimer emporte. Une ontologie detruit ses extraits ; un dataset
	// ne detruit rien et laisse ses ontologies decrire une source disparue.
	mux.HandleFunc("GET /api/v1/ontologies/{ontologyID}/deletion-cost", h.GetOntologyDeletionCost)
	mux.HandleFunc("GET /api/v1/datasets/{datasetID}/deletion-cost", h.GetDatasetDeletionCost)
	mux.HandleFunc("GET /api/v1/datasets/{datasetID}/path-layout", h.GetDatasetPathLayout)
	mux.HandleFunc("PUT /api/v1/datasets/{datasetID}/path-layout", h.SetDatasetPathLayout)

	mux.HandleFunc("POST /api/v1/datasets/{datasetID}/path-layout/trials", h.TryDatasetPathLayout)
	mux.HandleFunc("GET /api/v1/ontologies/{ontologyID}/projects", h.ListOntologyProjects)
	mux.HandleFunc("GET /api/v1/extracts/{extractID}/projects", h.ListExtractProjects)
	mux.HandleFunc("GET /api/v1/extracts/{extractID}/members", h.GetExtractMembers)
	// Les fichiers geles sont-ils encore la ? Geler protege le n, pas les
	// octets : une liste qui pointe vers des objets supprimes monte en liens
	// casses, qu'un carnet decouvre un open() a la fois.
	mux.HandleFunc("GET /api/v1/extracts/{extractID}/integrity", h.GetExtractIntegrity)
	mux.HandleFunc("PUT /api/v1/datasources/{datasourceID}/ownership", h.UpdateDatasourceOwner)
	// Les droits sur un connecteur : le dernier objet du catalogue qui ne se
	// partageait pas, ce qui poussait chaque personne d'une equipe a declarer
	// le sien, memes identifiants recopies a la main.
	mux.HandleFunc("GET /api/v1/datasources/{datasourceID}/access", h.ListDatasourceAccess)
	mux.HandleFunc("PUT /api/v1/datasources/{datasourceID}/access/{subjectType}/{subjectID}", h.SetDatasourceAccess)
	mux.HandleFunc("DELETE /api/v1/datasources/{datasourceID}/access/{subjectType}/{subjectID}", h.DeleteDatasourceAccess)
	mux.HandleFunc("PUT /api/v1/extracts/{extractID}", h.UpdateExtractMetadata)
	mux.HandleFunc("PUT /api/v1/extracts/{extractID}/ownership", h.UpdateExtractOwner)
	// Les lectures accordees sur un extrait, a cote de sa propriete : donner
	// une selection ne doit pas vouloir dire donner l'etude, ni s'en
	// dessaisir. Memes chemins que pour un dataset, parce que c'est la meme
	// question posee un cran plus loin.
	mux.HandleFunc("GET /api/v1/extracts/{extractID}/access", h.ListExtractAccess)
	mux.HandleFunc("PUT /api/v1/extracts/{extractID}/access/{subjectType}/{subjectID}", h.SetExtractAccess)
	mux.HandleFunc("DELETE /api/v1/extracts/{extractID}/access/{subjectType}/{subjectID}", h.DeleteExtractAccess)
	mux.HandleFunc("PUT /api/v1/extracts/{extractID}/access/{userID}", h.SetExtractAccess)
	mux.HandleFunc("DELETE /api/v1/extracts/{extractID}/access/{userID}", h.DeleteExtractAccess)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/extracts", h.ListProjectExtracts)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/extracts/{extractID}", h.AttachProjectExtract)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}/extracts/{extractID}", h.DetachProjectExtract)
	mux.HandleFunc("DELETE /api/v1/extracts/{extractID}", h.DeleteExtract)
	mux.HandleFunc("POST /api/v1/ontologies/{ontologyID}/query", h.QueryOntology)
	mux.HandleFunc("PUT /api/v1/ontologies/{ontologyID}", h.UpdateOntologyMetadata)
	// What this ontology says the data means, with the checks beside it, and
	// what one audited pass over the files found (ADR-047).
	mux.HandleFunc("GET /api/v1/ontologies/{ontologyID}/card", h.GetOntologyCard)
	mux.HandleFunc("PUT /api/v1/ontologies/{ontologyID}/card", h.SetOntologyCard)
	mux.HandleFunc("GET /api/v1/ontologies/{ontologyID}/structure-scan", h.GetOntologyStructureScan)
	mux.HandleFunc("PUT /api/v1/ontologies/{ontologyID}/structure-scan", h.SetOntologyStructureScan)
	mux.HandleFunc("DELETE /api/v1/ontologies/{ontologyID}", h.DeleteOntology)
	mux.HandleFunc("GET /api/v1/ontologies/{ontologyID}/access", h.ListOntologyAccess)
	mux.HandleFunc("PUT /api/v1/ontologies/{ontologyID}/access/{subjectType}/{subjectID}", h.SetOntologyAccess)
	mux.HandleFunc("DELETE /api/v1/ontologies/{ontologyID}/access/{subjectType}/{subjectID}", h.DeleteOntologyAccess)
	mux.HandleFunc("PUT /api/v1/ontologies/{ontologyID}/ownership", h.UpdateOntologyOwner)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/datasets", h.ListProjectDatasets)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/datasets/{datasetID}", h.AttachProjectDataset)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}/datasets/{datasetID}", h.DetachProjectDataset)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/ontology", h.GetProjectOntology)
	mux.HandleFunc("POST /api/v1/projects/{projectID}/ontology/scans", h.ScanProjectOntology)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/ontologies", h.ListProjectOntologies)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/ontologies/{ontologyID}", h.AttachProjectOntology)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}/ontologies/{ontologyID}", h.DetachProjectOntology)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/datasources", h.ListProjectDatasources)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/datasources/{datasourceID}", h.AttachProjectDatasource)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}/datasources/{datasourceID}", h.DetachProjectDatasource)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/repositories", h.ListProjectRepositories)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/repositories/{repositoryID}", h.AttachProjectRepository)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}/repositories/{repositoryID}", h.DetachProjectRepository)
	mux.HandleFunc("GET /api/v1/auth/login", h.DirectLogin)
	mux.HandleFunc("POST /api/v1/auth/session", h.CreateWebSession)
	mux.HandleFunc("DELETE /api/v1/auth/session", h.DeleteWebSession)
	// Workspace reverse-proxy must support all HTTP methods used by Jupyter.
	for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		mux.HandleFunc(method+" /workspaces/{workspaceID}", h.ProxyWorkspace)
		mux.HandleFunc(method+" /workspaces/{workspaceID}/{path...}", h.ProxyWorkspace)
		mux.HandleFunc(method+" /apps/{slug}", h.ProxyApp)
		mux.HandleFunc(method+" /apps/{slug}/{path...}", h.ProxyApp)
		mux.HandleFunc(method+" /dashboards/{slug}", h.ProxyApp)
		mux.HandleFunc(method+" /dashboards/{slug}/{path...}", h.ProxyApp)
		mux.HandleFunc(method+" /apis/{slug}", h.ProxyApp)
		mux.HandleFunc(method+" /apis/{slug}/{path...}", h.ProxyApp)
	}
	mux.HandleFunc("GET /api/v1/admin/attestations", h.ListAllAttestations)
	mux.HandleFunc("GET /api/v1/admin/users", h.ListUsers)
	mux.HandleFunc("POST /api/v1/admin/users", h.CreateUserAccount)
	mux.HandleFunc("PATCH /api/v1/admin/users/{userID}", h.UpdateUserAccount)
	mux.HandleFunc("POST /api/v1/admin/users/{userID}/password", h.ResetUserPassword)
	mux.HandleFunc("POST /api/v1/admin/users/{userID}/password-reset-email", h.SendUserPasswordResetEmail)
	// Disabling rather than deleting: it stops access at once and keeps the
	// audit trail attributable, which deletion does not.
	mux.HandleFunc("POST /api/v1/admin/users/{userID}/deactivation", h.DeactivateUserAccount)
	mux.HandleFunc("DELETE /api/v1/admin/users/{userID}/deactivation", h.ReactivateUserAccount)
	mux.HandleFunc("DELETE /api/v1/admin/users/{userID}", h.DeleteUserAccount)
	mux.HandleFunc("GET /api/v1/admin/users/{userID}/owned", h.GetUserOwnedResources)
	mux.HandleFunc("GET /api/v1/admin/modules", h.GetModulesStatus)
	mux.HandleFunc("GET /api/v1/admin/executions", h.ListAdminExecutions)
	mux.HandleFunc("DELETE /api/v1/admin/executions/{kind}/{executionID}", h.StopAdminExecution)
	mux.HandleFunc("GET /api/v1/admin/overview", h.GetAdminOverview)
	mux.HandleFunc("GET /api/v1/admin/health", h.GetPlatformHealth)
	// A project's environment variables: the settings the work needs, as
	// opposed to the credentials a person carries.
	mux.HandleFunc("GET /api/v1/projects/{projectID}/variables", h.ListProjectVariables)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/variables/{name}", h.UpsertProjectVariable)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}/variables/{name}", h.DeleteProjectVariable)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/organization-roles", h.ListProjectOrganizationRoles)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/organization-roles/{organizationID}", h.SetProjectOrganizationRole)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}/organization-roles/{organizationID}", h.DeleteProjectOrganizationRole)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/team-roles", h.ListProjectTeamRoles)
	mux.HandleFunc("PUT /api/v1/projects/{projectID}/team-roles/{teamID}", h.SetProjectTeamRole)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}/team-roles/{teamID}", h.DeleteProjectTeamRole)
	// Tokens that belong to a project, for callers that are not people.
	mux.HandleFunc("GET /api/v1/projects/{projectID}/tokens", h.ListProjectTokens)
	mux.HandleFunc("POST /api/v1/projects/{projectID}/tokens", h.CreateProjectToken)
	mux.HandleFunc("DELETE /api/v1/projects/{projectID}/tokens/{tokenID}", h.DeleteProjectToken)
	mux.HandleFunc("GET /api/v1/user/api-tokens", h.ListAPITokens)
	mux.HandleFunc("POST /api/v1/user/api-tokens", h.CreateAPIToken)
	mux.HandleFunc("DELETE /api/v1/user/api-tokens/{tokenID}", h.DeleteAPIToken)
	mux.HandleFunc("GET /api/v1/admin/software-inventory", h.GetSoftwareInventory)
	mux.HandleFunc("GET /api/v1/admin/software-inventory.csv", h.ExportSoftwareInventoryCSV)
	mux.HandleFunc("GET /api/v1/admin/health/history", h.GetPlatformHealthHistory)
	// The way out for a component that noticed something. The validator runs
	// nightly and recorded its failures without announcing them, for eight
	// nights.
	mux.HandleFunc("POST /api/v1/admin/alerts", h.PostComponentAlert)
	mux.HandleFunc("GET /api/v1/admin/settings", h.ListPlatformSettings)
	mux.HandleFunc("PUT /api/v1/admin/settings/{key}", h.UpdatePlatformSetting)
	mux.HandleFunc("GET /api/v1/admin/inventory", h.GetAdminInventory)
	mux.HandleFunc("GET /api/v1/admin/data-usage", h.GetAdminDataUsage)
	mux.HandleFunc("GET /api/v1/admin/data-usage.csv", h.ExportAdminDataUsageCSV)
	mux.HandleFunc("GET /api/v1/admin/team-usage", h.GetAdminTeamUsage)
	mux.HandleFunc("GET /api/v1/admin/team-usage.csv", h.GetAdminTeamUsageCSV)
	mux.HandleFunc("GET /api/v1/admin/rbac-matrix", h.GetAdminRBACMatrix)
	mux.HandleFunc("GET /api/v1/admin/rbac-matrix.csv", h.ExportAdminRBACMatrixCSV)
	mux.HandleFunc("GET /api/v1/roles", h.ListAssignableRoles)
	mux.HandleFunc("GET /api/v1/admin/rbac-policy", h.GetAdminRBACPolicy)
	mux.HandleFunc("PUT /api/v1/admin/rbac-policy", h.UpdateAdminRBACPolicy)
	mux.HandleFunc("GET /api/v1/admin/storage-capacity", h.GetAdminStorageCapacity)
	mux.HandleFunc("GET /api/v1/admin/activity", h.GetActivityReport)
	mux.HandleFunc("GET /api/v1/admin/storage-endpoints", h.ListAdminStorageEndpoints)
	mux.HandleFunc("POST /api/v1/admin/storage-endpoints", h.CreateAdminStorageEndpoint)
	mux.HandleFunc("PUT /api/v1/admin/storage-endpoints/{endpointID}", h.UpdateAdminStorageEndpoint)
	mux.HandleFunc("DELETE /api/v1/admin/storage-endpoints/{endpointID}", h.DeleteAdminStorageEndpoint)
	mux.HandleFunc("POST /api/v1/admin/storage-endpoints/{endpointID}/test", h.TestAdminStorageEndpoint)
	mux.HandleFunc("GET /api/v1/admin/organizations", h.ListOrganizations)
	mux.HandleFunc("POST /api/v1/admin/organizations", h.CreateOrganization)
	mux.HandleFunc("PATCH /api/v1/admin/organizations/{organizationID}", h.RenameOrganization)
	mux.HandleFunc("DELETE /api/v1/admin/organizations/{organizationID}", h.DeleteOrganization)
	// Qui administre ce que l'organisation possede : un droit nomme, pas une
	// appartenance.
	mux.HandleFunc("GET /api/v1/admin/organizations/{organizationID}/policy", h.GetOrganizationPolicy)
	mux.HandleFunc("PUT /api/v1/admin/organizations/{organizationID}/policy", h.UpdateOrganizationPolicy)
	mux.HandleFunc("GET /api/v1/admin/organizations/{organizationID}/administrators", h.ListOrganizationAdmins)
	mux.HandleFunc("PUT /api/v1/admin/organizations/{organizationID}/administrators/{subjectType}/{subjectID}", h.AddOrganizationAdmin)
	mux.HandleFunc("DELETE /api/v1/admin/organizations/{organizationID}/administrators/{subjectType}/{subjectID}", h.RemoveOrganizationAdmin)
	mux.HandleFunc("GET /api/v1/admin/organizations/{organizationID}/members", h.ListOrganizationMembers)
	mux.HandleFunc("GET /api/v1/admin/organizations/{organizationID}/teams", h.ListTeams)
	mux.HandleFunc("POST /api/v1/admin/organizations/{organizationID}/teams", h.CreateTeam)
	mux.HandleFunc("PUT /api/v1/admin/teams/{teamID}", h.UpdateTeam)
	mux.HandleFunc("DELETE /api/v1/admin/teams/{teamID}", h.DeleteTeam)
	mux.HandleFunc("GET /api/v1/admin/teams/{teamID}/members", h.ListTeamMembers)
	mux.HandleFunc("POST /api/v1/admin/teams/{teamID}/members", h.AddTeamMember)
	mux.HandleFunc("DELETE /api/v1/admin/teams/{teamID}/members/{userID}", h.RemoveTeamMember)
	mux.HandleFunc("PUT /api/v1/admin/organizations/{organizationID}/members/{userID}", h.AddOrganizationMember)
	mux.HandleFunc("DELETE /api/v1/admin/organizations/{organizationID}/members/{userID}", h.RemoveOrganizationMember)

	// The Enterprise surfaces, if this binary has them. In a Community build
	// this call registers nothing, because the implementation it resolves to is
	// the stub: the routes are absent rather than forbidden.
	//
	// The call site is Community and the implementation is Enterprise, which is
	// the seam working as intended. Forgetting this line once already made every
	// Enterprise route fall through to the SPA and return the application's HTML
	// with a 200 - a shape that looks alive from a browser and is dead to every
	// client.
	registerEnterpriseRoutes(mux, h)

	mux.HandleFunc("GET /swagger", GetSwaggerUI)
	mux.HandleFunc("GET /swagger/", GetSwaggerUI)
	mux.HandleFunc("GET /swagger/openapi.yaml", GetOpenAPI)
	mux.HandleFunc("GET /swagger/openapi.public.yaml", GetPublicOpenAPI)
	mux.HandleFunc("GET /swagger/assets/{file}", GetSwaggerAsset)

	// Scope enforcement sits inside the audit middleware so a refusal is
	// recorded like any other outcome: "this token tried and was stopped"
	// is exactly what an audit is for.
	// The credential is resolved outside the audit middleware, because that
	// one emits its event after the handler has returned and reads the request
	// it was handed: a context value added further in would be out of reach.
	// Security headers outermost: they belong on every answer, including the
	// refusals the layers below produce and the ones that never reach a
	// handler at all.
	handler := h.SecurityHeaders(h.RecordActingCredential(h.AuditMutations(h.EnforceTokenScopes(mux))))

	// The platform is also its own client: an agent calling the API as its
	// owner goes through this same chain, audit included, and reads the same
	// document a person reads at /swagger.
	h.AttachAPI(handler, openAPISpec)

	return &http.Server{
		Addr:    cfg.ListenAddr,
		Handler: handler,
	}
}
