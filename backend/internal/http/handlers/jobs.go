package handlers

import (
	"encoding/json"
	"fmt"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/platformrole"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/auth"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/job"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/notify"
	noryxruntime "github.com/Noryxlab/NoryxLab-CE/backend/internal/runtime"
)

type createJobRequest struct {
	ProjectID    string   `json:"projectId"`
	Name         string   `json:"name"`
	Image        string   `json:"image"`
	Command      []string `json:"command"`
	Args         []string `json:"args"`
	HardwareTier string   `json:"hardwareTier"`
}

func (h Handlers) ListJobs(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.requireUserID(w, r)
	if !ok {
		return
	}
	h.syncJobsFromRuntime()
	items, err := h.jobStore.List()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list jobs"})
		return
	}
	projectFilter := strings.TrimSpace(r.URL.Query().Get("projectId"))
	filtered := make([]job.Job, 0, len(items))
	for _, item := range items {
		if projectFilter != "" && item.ProjectID != projectFilter {
			continue
		}
		if !h.hasProjectMembership(userID, item.ProjectID) {
			continue
		}
		filtered = append(filtered, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": filtered})
}

func (h Handlers) CreateJob(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	// La matrice decide (ADR-049).
	if !h.requireCapability(w, identity, platformrole.LaunchJob) {
		return
	}
	userID := identity.UserID()

	var req createJobRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	_, _ = h.launchJob(w, r, identity, userID, req, "")
}

// launchJob est ce que CreateJob faisait en entier, separe de la lecture du
// corps de la requete pour qu'un rejeu puisse emprunter exactement le meme
// chemin.
//
// Rejouer par un chemin a lui aurait ete la facon sure de produire un run qui
// ressemble au premier sans l'etre : deux endroits qui resolvent les montages,
// deux endroits qui posent les etiquettes, et une divergence qu'on ne verrait
// que le jour ou un resultat ne retombe pas.
func (h Handlers) launchJob(w http.ResponseWriter, r *http.Request, identity auth.Identity, userID string, req createJobRequest, rerunOf string) (job.Job, bool) {
	req.ProjectID = strings.TrimSpace(req.ProjectID)
	req.Name = strings.TrimSpace(req.Name)
	req.Image = strings.TrimSpace(req.Image)
	tier, tierFound := h.resolveHardwareTier(req.HardwareTier)
	if !tierFound {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown hardwareTier"})
		return job.Job{}, false
	}
	if req.ProjectID == "" || req.Image == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "projectId and image are required"})
		return job.Job{}, false
	}
	if !h.requireProjectRole(w, req.ProjectID, userID, actionLaunch, "job launch") {
		return job.Job{}, false
	}
	exists, err := h.projectExists(req.ProjectID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to verify project"})
		return job.Job{}, false
	}
	if !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "project not found"})
		return job.Job{}, false
	}

	imageDigest := h.resolveImageDigest(req.Image)
	req.Image = pinnedImage(req.Image, imageDigest)

	if !h.withinProjectQuota(w, req.ProjectID, "job", hardwareTierLimits{CPULimit: tier.CPULimit, MemoryLimit: tier.MemoryLimit}) {
		return job.Job{}, false
	}

	jobName := "job-" + shortID()
	record := job.New(req.ProjectID, req.Name, req.Image, jobName, req.Command, req.Args)
	// The tier is kept on the record: a quota measured from Kubernetes would
	// need the cluster to answer, and what a finished job consumed would be
	// lost with its pod.
	record.HardwareTier = tier.ID
	record.ImageDigest = imageDigest
	// Qui lance, parce que ce sont ses droits qui remplissent la charge : les
	// datasets resolus trois lignes plus haut le sont pour cette identite.
	record.OwnerUserID = userID

	attachedRepos, attachedDatasets, err := h.resolveProjectWorkspaceResources(req.ProjectID, identity, true)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to resolve project resources"})
		return job.Job{}, false
	}
	// What this run will read, written on the record before it starts.
	//
	// The project's attachments change; a result does not. Asked in two years
	// which data produced a figure, a platform that can only answer "whatever
	// was attached to that project today" has not answered.
	record.Datasets = jobDatasetsFrom(attachedDatasets)
	// Et le code, au commit ou il etait.
	//
	// Un depot est clone sur une reference, et une reference bouge : garder
	// « main » repond a « quel code a produit ce chiffre » avec le code
	// d'aujourd'hui. La resolution est au mieux - une forge muette laisse le
	// commit vide, ce qui se lit « inconnu » et n'empeche pas le run.
	record.RerunOf = rerunOf
	record.Repositories = jobRepositoriesFrom(attachedRepos, resolveCommitSHAAs,
		func(secretName string) string {
			if strings.TrimSpace(secretName) == "" {
				return ""
			}
			value, err := h.resolveRepositorySecretValueForWorkspace(userID, secretName)
			if err != nil {
				return ""
			}
			return value
		})

	// Un rejeu dit en quoi il n'est pas identique.
	//
	// Pas un refus : refuser rendrait le bouton inutile des que quoi que ce
	// soit a bouge. Pas un silence non plus - un rejeu qui lit d'autres
	// donnees et sort un autre chiffre sans le dire est exactement la panne
	// que toute cette trace existe pour empecher.
	if strings.TrimSpace(rerunOf) != "" {
		if original, found, err := h.jobStore.GetByID(rerunOf); err == nil && found {
			record.Divergences = compareProvenance(original, record.Datasets, record.Repositories)
		}
	}

	// Et les extraits, pour la meme raison exactement.
	//
	// Un extrait est une liste de fichiers gelee : c'est ce qui permet de
	// rejouer un calcul sur les memes octets dans deux ans. Un job ne pouvait
	// pas en monter, donc l'objet servait en interactif et nulle part ailleurs,
	// et "le meme n" se refaisait a la main dans le code.
	montage := h.extractMountFor(req.ProjectID, attachedDatasets)

	// Les selections dont le projet n'a pas attache le bucket. Le remplisseur
	// tourne AVANT la charge et non a cote : une demi-selection est une autre
	// etude, et une mauvaise reponse servie vite reste mauvaise.
	extractTree, extractFiller, err := h.extractFillFor(jobName, req.Image, montage)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return job.Job{}, false
	}
	montage.TreeMounted = extractTree != nil
	record.Extracts = montage.Names

	datasourceEnv, err := h.resolveProjectDatasourceEnv(req.ProjectID, userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to resolve project datasources"})
		return job.Job{}, false
	}
	userSecretData, err := h.workloadEnvData(req.ProjectID, userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to resolve user secrets"})
		return job.Job{}, false
	}
	// Always through the bootstrap, the way an app is.
	//
	// It used to run only when the caller named no command - and the screen
	// names one. The jobs dialog sends what the user typed as `command`, so
	// every job and every schedule started from the UI ran as the container's
	// entrypoint with none of the platform's setup: no extract tree under
	// /extracts, no repository in /repos, no requirements installed. The
	// bootstrap secret was mounted beside it and read by nobody, which is what
	// gave the gate away.
	//
	// Apps never had it and merge the two fields into one launch argv. These
	// do the same now, because that is what the fields are for: `command` and
	// `args` say what to run, not whether the platform should prepare the
	// environment first.
	command := []string{"/bin/sh", "-lc"}
	args := []string{jobBootstrapScript(append(append([]string{}, req.Command...), req.Args...), attachedRepos, montage)}

	if h.runtime != nil {
		bootstrapSecretName := jobName + "-bootstrap"
		secretMounts := []noryxruntime.SecretMount{}
		if data := extractSecretData(montage); data != nil {
			if err := h.runtime.CreateSecret(noryxruntime.SecretSpec{
				Name: bootstrapSecretName,
				Data: data,
				Labels: map[string]string{
					"app.kubernetes.io/name": "noryx-workload-bootstrap",
					"noryx.io/job-id":        record.ID,
				},
			}); err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "kubernetes job bootstrap secret create failed: " + err.Error()})
				return job.Job{}, false
			}
			secretMounts = append(secretMounts, noryxruntime.SecretMount{
				SecretName: bootstrapSecretName,
				MountPath:  "/var/run/noryx/bootstrap",
				ReadOnly:   true,
			})
		}
		userSecretName := jobName + "-user-secrets"
		if len(userSecretData) > 0 {
			if err := h.runtime.CreateSecret(noryxruntime.SecretSpec{
				Name: userSecretName,
				Data: userSecretData,
				Labels: map[string]string{
					"app.kubernetes.io/name": "noryx-workload-user-secrets",
					"noryx.io/job-id":        record.ID,
				},
			}); err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "kubernetes job user secret create failed: " + err.Error()})
				return job.Job{}, false
			}
		}
		volumes, err := h.ensureProjectVolume(req.ProjectID)
		if err != nil {
			_ = h.runtime.DeleteSecret(userSecretName)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to prepare project volume: " + err.Error()})
			return job.Job{}, false
		}
		datasetVolumes, err := h.ensureDatasetVolumeMounts(attachedDatasets)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to prepare direct S3 dataset mounts: " + err.Error()})
			return job.Job{}, false
		}

		// Ce que le projet a attache, et rien d'autre a decider ici.
		volumes = append(volumes, datasetVolumes...)
		if extractTree != nil {
			volumes = append(volumes, *extractTree)
		}

		err = h.runtime.CreateJob(noryxruntime.JobSpec{
			JobName:                 jobName,
			Image:                   req.Image,
			Command:                 command,
			Args:                    args,
			Init:                    extractFiller,
			Env:                     append(h.workloadBaseEnv(datasourceEnv), secretEnvRefs(userSecretName, userSecretData)...),
			CPURequest:              tier.CPURequest,
			CPULimit:                tier.CPULimit,
			MemRequest:              tier.MemoryRequest,
			MemLimit:                tier.MemoryLimit,
			EphemeralStorageRequest: tier.EphemeralStorageRequest,
			EphemeralStorageLimit:   tier.EphemeralStorageLimit,
			Secrets:                 secretMounts,
			PullSecret:              h.registryPullSecret,
			Volumes:                 volumes,
			Labels: withEgressProfile(map[string]string{
				"app.kubernetes.io/name": "noryx-job",
				"noryx.io/project-id":    req.ProjectID,
				"noryx.io/job-id":        record.ID,
				"noryx.io/hardware-tier": tier.ID,
			}, h.workloadEgressProfile(req.ProjectID)),
		})
		if err != nil {
			_ = h.runtime.DeleteSecret(userSecretName)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "kubernetes job launch failed: " + err.Error()})
			return job.Job{}, false
		}
	}
	if err := h.jobStore.Create(record); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save job"})
		return job.Job{}, false
	}
	// Ce que cette charge a recu, pour la meme raison qu'un workspace : ce
	// qu'elle lit ensuite ne passe pas par cette API.
	montes := make([]string, 0, len(attachedDatasets))
	reglementes := 0
	for _, item := range attachedDatasets {
		montes = append(montes, item.Name)
		if h.isRegulatedClassification(item.Classification) {
			reglementes++
		}
	}
	h.emitAudit(r, userID, "job.launch", "job", record.ID, record.ProjectID, "success", "", map[string]any{
		"name":         record.Name,
		"jobName":      record.JobName,
		"image":        record.Image,
		"hardwareTier": tier.ID,
		"datasets":     montes,
		"regulated":    reglementes,
		// A job writes without anybody watching, so the trail is the only
		// place the co-mount rule can be read after the fact.
		"readOnlyForCoMount": readOnlyForCoMount(attachedDatasets),
	})
	writeJSON(w, http.StatusCreated, record)
	return record, true
}

func (h Handlers) DeleteJob(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.requireUserID(w, r)
	if !ok {
		return
	}
	jobID := strings.TrimSpace(r.PathValue("jobID"))
	record, found, err := h.jobStore.GetByID(jobID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read job"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "job not found"})
		return
	}
	if !h.requireProjectRole(w, record.ProjectID, userID, actionLaunch, "job deletion") {
		return
	}
	if h.runtime != nil {
		if err := h.runtime.DeleteJob(record.JobName); err != nil && !isNotFoundError(err) {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "kubernetes job delete failed: " + err.Error()})
			return
		}
		if err := h.runtime.DeleteSecret(record.JobName + "-user-secrets"); err != nil && !isNotFoundError(err) {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "kubernetes job user secret delete failed: " + err.Error()})
			return
		}
	}
	if err := h.jobStore.Delete(record.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete job"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
	h.emitAudit(r, userID, "job.delete", "job", record.ID, record.ProjectID, "success", "", map[string]any{
		"name":    record.Name,
		"jobName": record.JobName,
	})
}

func (h Handlers) GetJobLogs(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}
	userID := identity.UserID()
	jobID := strings.TrimSpace(r.PathValue("jobID"))
	record, found, err := h.jobStore.GetByID(jobID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read job"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "job not found"})
		return
	}
	if !h.requireProjectRole(w, record.ProjectID, userID, actionLaunch, "job logs access") {
		return
	}
	// Et la personne, comme pour un workspace.
	//
	// Un job est rempli pour une seule identite : les datasets dedans sont
	// ceux que son lanceur peut lire. Ses journaux impriment couramment
	// quelques lignes du jeu pour verifier un script, et le seul role de
	// projet les ouvrait a des collegues sans aucun droit sur cette donnee.
	// Une ligne anterieure a ce champ ne porte pas de lanceur et retombe sur
	// le role de projet, pour ne rien casser d'existant.
	if lanceur := strings.TrimSpace(record.OwnerUserID); lanceur != "" &&
		!h.isGlobalAdmin(identity) && !strings.EqualFold(lanceur, userID) {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "a job's logs are read by the person who launched it; it carries their rights over the data",
		})
		return
	}
	logReader, ok := h.runtime.(noryxruntime.JobLogReader)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "job logs not supported by runtime"})
		return
	}
	tailLines := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("tailLines")); raw != "" {
		if n, parseErr := strconv.Atoi(raw); parseErr == nil && n > 0 {
			tailLines = n
		}
	}
	logs, err := logReader.GetJobLogs(record.JobName, tailLines)
	if err != nil {
		if strings.TrimSpace(record.Result) != "" {
			writeJSON(w, http.StatusOK, map[string]any{
				"jobId": record.ID, "jobName": record.JobName, "projectId": record.ProjectID,
				"podName": "", "logs": record.Result, "persisted": true,
			})
			return
		}
		if record.Status == "running" || record.Status == "submitted" {
			writeJSON(w, http.StatusOK, map[string]any{
				"jobId": record.ID, "jobName": record.JobName, "projectId": record.ProjectID,
				"podName": "", "logs": "Le job est en cours. Les logs ne sont pas encore disponibles.", "pending": true,
			})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "job logs fetch failed: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jobId":     record.ID,
		"jobName":   record.JobName,
		"projectId": record.ProjectID,
		"podName":   logs.PodName,
		"logs":      logs.Logs,
	})
}

func (h Handlers) syncJobsFromRuntime() {
	discovery, ok := h.runtime.(noryxruntime.JobDiscovery)
	if !ok {
		return
	}
	items, err := discovery.ListJobs()
	if err != nil {
		return
	}
	for _, item := range items {
		if strings.TrimSpace(item.JobID) == "" || strings.TrimSpace(item.ProjectID) == "" {
			continue
		}
		existing, found, err := h.jobStore.GetByID(item.JobID)
		if err != nil {
			continue
		}
		record := job.Job{
			ID:          strings.TrimSpace(item.JobID),
			ProjectID:   strings.TrimSpace(item.ProjectID),
			Name:        strings.TrimSpace(item.JobName),
			Image:       strings.TrimSpace(item.Image),
			JobName:     strings.TrimSpace(item.JobName),
			Status:      strings.TrimSpace(item.Status),
			CreatedAt:   item.CreatedAt,
			CompletedAt: item.CompletedAt,
		}
		if record.CreatedAt.IsZero() {
			record.CreatedAt = time.Now().UTC()
		}
		// Ce qui a reellement tourne, quand rien ne l'avait enregistre.
		//
		// Un job lance par l'API resout son empreinte avant de partir
		// (ADR-056). Les executions qu'une planification produit sont creees
		// par Kubernetes : personne n'a rien resolu, et leur image est restee
		// l'etiquette que la planification nomme. Le pod, lui, sait sur quelle
		// empreinte il a tourne, et c'est la seule provenance que ces
		// executions puissent avoir.
		//
		// Jamais par-dessus une empreinte deja enregistree : celle du
		// lancement a ete resolue avant de lancer et vaut mieux qu'une lecture
		// apres coup, qui rend vide des que le pod a disparu.
		if digest := strings.TrimSpace(item.ImageDigest); digest != "" && strings.TrimSpace(record.ImageDigest) == "" {
			record.ImageDigest = digest
		}
		if found {
			record = existing
			if v := strings.TrimSpace(item.Status); v != "" {
				record.Status = v
			}
			if v := strings.TrimSpace(item.Image); v != "" {
				record.Image = v
			}
			// Apres la reprise de l'enregistrement stocke, sinon elle
			// l'effacerait : `record = existing` remplace tout ce qui
			// precede.
			if digest := strings.TrimSpace(item.ImageDigest); digest != "" && strings.TrimSpace(record.ImageDigest) == "" {
				record.ImageDigest = digest
			}
			if item.CompletedAt != nil {
				record.CompletedAt = item.CompletedAt
			}
		}
		if (record.Status == "succeeded" || record.Status == "failed") && strings.TrimSpace(record.Result) == "" {
			if logReader, ok := h.runtime.(noryxruntime.JobLogReader); ok {
				if logs, logErr := logReader.GetJobLogs(record.JobName, 2000); logErr == nil {
					record.Result = strings.TrimSpace(logs.Logs)
				}
			}
			if strings.TrimSpace(record.Result) == "" {
				record.Result = "[aucune sortie produite]"
			}
			// A job killed for memory leaves truncated output and no
			// explanation: the logs stop mid-sentence, which reads like the
			// script crashing. Kubernetes calls it "BackoffLimitExceeded" on
			// the job itself, which describes the retry policy giving up. The
			// reason lives on the pod, so the platform goes and asks, and says
			// it above the output rather than leaving the reader to guess.
			if record.Status == "failed" {
				if reader, ok := h.runtime.(noryxruntime.JobFailureReader); ok {
					if killed, err := reader.JobOutOfMemory(record.JobName); err == nil && killed {
						record.Result = outOfMemoryNotice + "\n\n" + record.Result
					}
				}
			}
		}
		record.ResultAvailable = strings.TrimSpace(record.Result) != ""
		if found {
			h.alertOnJobFailure(existing, record)
		}
		_ = h.jobStore.Upsert(record)
	}
}

// alertOnJobFailure raises an alert when a job crosses into failure.
//
// Only a transition alerts, never a status observed for the first time:
// otherwise every restart would replay the whole history of past failures and
// the channel would be useless within a week. The cost is that a job which
// fails while the backend is down is not announced; its failure is still
// visible in the run history and in the platform health report.
func (h Handlers) alertOnJobFailure(previous, current job.Job) {
	if !isFailedJobStatus(current.Status) || isFailedJobStatus(previous.Status) {
		return
	}
	details := map[string]any{
		"jobId":     current.ID,
		"projectId": current.ProjectID,
		"image":     current.Image,
	}
	if current.CompletedAt != nil {
		details["completedAt"] = current.CompletedAt.UTC().Format(time.RFC3339)
	}
	if excerpt := strings.TrimSpace(current.Result); excerpt != "" {
		// The tail is where a stack trace ends, and an alert is read on a
		// phone: enough to triage, not the whole log.
		details["excerpt"] = lastLines(excerpt, 5)
	}
	h.notifier.SendAsync(notify.Alert{
		Severity: notify.SeverityWarning,
		Event:    "job.failed",
		Summary:  "job failed: " + jobDisplayName(current),
		Details:  details,
	})
}

func isFailedJobStatus(status string) bool {
	return strings.EqualFold(strings.TrimSpace(status), "failed")
}

func jobDisplayName(record job.Job) string {
	if name := strings.TrimSpace(record.Name); name != "" {
		return name
	}
	return strings.TrimSpace(record.JobName)
}

// lastLines returns the final n non-empty lines of text.
func lastLines(text string, n int) string {
	lines := []string{}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

func jobBootstrapScript(userArgs []string, attachedRepos []workspaceAttachedRepo, montage extractMount) string {
	lines := []string{
		"set -e",
		fmt.Sprintf("mkdir -p %s %s %s", workspaceProjectMountPath, workspaceReposPath, workspaceDatasetsPath),
	}
	lines = append(lines, debMirrorBootstrapLines()...)
	lines = append(lines, requirementsBootstrapLines()...)
	// L'arbre des extraits, avant le code : il lit dedans.
	lines = append(lines, extractBootstrapLines(workspaceProjectMountPath, montage.Manifest != "" && !montage.TreeMounted, montage.Refused, montage.Skipped)...)
	for _, repo := range attachedRepos {
		repoDir := workspaceReposPath + "/" + sanitizeWorkspacePathName(repo.Name)
		lines = append(lines, repositoryBootstrapLines(repo, repoDir)...)
	}
	// Chaque mot reste un mot, comme pour une app.
	//
	// Les mots etaient rejoints par des espaces et relus par le shell, donc un
	// argument contenant une espace se cassait en deux. Le defaut dormait tant
	// que l'ecran des jobs contournait ce script; il est vivant maintenant
	// qu'il y passe.
	if words := commandWords(userArgs); len(words) > 0 {
		lines = append(lines, "exec "+strings.Join(launchWords(words), " "))
	} else {
		lines = append(lines, "echo 'job finished: no command provided'")
	}
	return strings.Join(lines, "\n")
}

// jobDatasetsFrom records the mounts as they were, not as the dataset is now.
//
// The name and bucket travel with the identifier because a dataset that has
// since been renamed, moved between buckets or deleted still has to mean
// something to whoever reads this later - which is the whole point of writing
// it down at the moment it was true.
func jobDatasetsFrom(attached []workspaceAttachedDataset) []job.Dataset {
	out := make([]job.Dataset, 0, len(attached))
	for _, item := range attached {
		out = append(out, job.Dataset{
			ID:       item.ID,
			Name:     item.Name,
			Bucket:   item.Bucket,
			Prefix:   item.Prefix,
			ReadOnly: item.ReadOnly,
			// The reason travels with the flag: "read-only" alone sends the
			// owner of a dataset looking for a right they already hold.
			ReadOnlyReason: item.ReadOnlyReason,
		})
	}
	return out
}
