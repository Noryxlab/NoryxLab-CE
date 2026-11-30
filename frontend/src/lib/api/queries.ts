import {
  useQueries,
  useQuery,
  useQueryClient,
  type UseQueryOptions,
} from "@tanstack/react-query";
import {
  projectOrganizationRolesApi,
  projectTeamRolesApi,
  adminApi,
  appsApi,
  cronJobsApi,
  apisApi,
  dashboardsApi,
  projectTokensApi,
  datasetsApi,
  datasourcesApi,
  egressApi,
  environmentsApi,
  flowsApi,
  jobsApi,
  ontologiesApi,
  platformApi,
  productionApi,
  projectsApi,
  projectVariablesApi,
  repositoriesApi,
  secretsApi,
  teamsApi,
  mountsApi,
  workspacesApi,
} from "./endpoints";
import type { Workflow } from "./types";
import { describeStatus } from "@/components/ui/badge";

/**
 * Query keys, centralised so mutations can invalidate precisely instead of
 * refetching everything. `qk.project(id)` is a prefix of every project-scoped
 * key, so invalidating it drops the whole project subtree.
 */
export const qk = {
  version: ["version"] as const,
  platformOverview: ["platform", "overview"] as const,
  aiServices: ["ai-services", "status"] as const,
  agents: ["agents"] as const,
  agentRuns: (id: string) => ["agents", id, "runs"] as const,
  agentTeams: ["agent-teams"] as const,
  workflows: ["workflows"] as const,
  workflowRuns: (id: string) => ["workflows", id, "runs"] as const,
  agentGovernance: ["admin", "agent-governance"] as const,
  adminRbacPolicy: ["admin", "rbac-policy"] as const,
  adminStorageCapacity: ["admin", "storage-capacity"] as const,
  assignableRoles: ["roles"] as const,
  agentMandates: (teamId: string) =>
    ["agent-teams", teamId, "mandates"] as const,
  hardwareTiers: ["hardware-tiers"] as const,
  classifications: ["classifications"] as const,
  preferences: ["user", "preferences"] as const,
  organizations: ["organizations"] as const,
  projectVariables: (projectId: string) =>
    ["projects", projectId, "variables"] as const,
  buildLogs: (buildId: string) => ["builds", buildId, "logs"] as const,
  myOrganizations: ["organizations", "mine"] as const,

  projects: ["projects"] as const,
  /** Ou un objet du catalogue est monte. La cle porte le genre, parce que
   *  trois objets differents repondent a la meme question. */
  resourceMounts: (kind: string, id: string) => ["mounts", kind, id] as const,
  project: (projectId: string) => ["projects", projectId] as const,
  projectDatasets: (projectId: string) =>
    ["projects", projectId, "datasets"] as const,
  projectDatasources: (projectId: string) =>
    ["projects", projectId, "datasources"] as const,
  projectOntologies: (projectId: string) =>
    ["projects", projectId, "ontologies"] as const,
  projectExtracts: (projectId: string) =>
    ["projects", projectId, "extracts"] as const,
  projectRepositories: (projectId: string) =>
    ["projects", projectId, "repositories"] as const,
  projectFiles: (projectId: string, path: string) =>
    ["projects", projectId, "files", path] as const,
  projectEgress: (projectId: string) =>
    ["projects", projectId, "egress"] as const,

  workspaces: (projectId?: string) =>
    ["workspaces", projectId ?? "all"] as const,
  jobs: (projectId?: string) => ["jobs", projectId ?? "all"] as const,
  jobLogs: (jobId: string) => ["jobs", "logs", jobId] as const,
  cronJobs: (projectId?: string) => ["cronjobs", projectId ?? "all"] as const,
  apps: (projectId?: string) => ["apps", projectId ?? "all"] as const,
  appLogs: (appId: string) => ["apps", "logs", appId] as const,
  workspaceStartup: (id: string) => ["workspaces", id, "startup"] as const,
  appUsage: (appId: string) => ["apps", appId, "usage"] as const,
  projectUsage: (projectId: string) =>
    ["projects", projectId, "usage"] as const,
  appRevisions: (appId: string) => ["apps", appId, "revisions"] as const,
  dashboards: (projectId?: string) =>
    ["dashboards", projectId ?? "all"] as const,
  apis: (projectId?: string) => ["apis", projectId ?? "all"] as const,
  projectTokens: (projectId: string) =>
    ["projects", projectId, "tokens"] as const,
  production: ["production", "apps"] as const,

  datasets: ["datasets"] as const,
  ontologyAccess: (ontologyId: string) => ["ontology-access", ontologyId] as const,
  extractAccess: (extractId: string) => ["extract-access", extractId] as const,
  datasourceAccess: (datasourceId: string) => ["datasource-access", datasourceId] as const,
  datasetAccess: (datasetId: string) =>
    ["datasets", datasetId, "access"] as const,
  datasetUsage: (datasetId: string) =>
    ["datasets", datasetId, "usage"] as const,
  datasetObjects: (datasetId: string, prefix: string) =>
    ["datasets", datasetId, "objects", prefix] as const,

  datasources: ["datasources"] as const,
  datasourceDefinitions: ["datasource-definitions"] as const,
  ontologies: ["ontologies"] as const,
  extracts: ["extracts"] as const,
  datasetPathLayout: (datasetId: string) =>
    ["datasets", datasetId, "path-layout"] as const,
  ontologyCard: (ontologyId: string) => ["ontologies", ontologyId, "card"] as const,
  ontologyFreshness: (ontologyId: string) =>
    ["ontologies", ontologyId, "freshness"] as const,
  ontologyCompleteness: (ontologyId: string) =>
    ["ontologies", ontologyId, "completeness"] as const,
  ontologyScans: (ontologyId: string) => ["ontologies", ontologyId, "scans"] as const,
  ontologyContent: (ontologyId: string) => ["ontologies", ontologyId, "content"] as const,
  ontologyExtracts: (ontologyId: string) =>
    ["ontologies", ontologyId, "extracts"] as const,
  repositories: ["repositories"] as const,
  secrets: ["secrets"] as const,

  environments: (projectId?: string) =>
    ["environments", projectId ?? "all"] as const,
  builds: (projectId?: string) => ["builds", projectId ?? "all"] as const,
  dockerfile: (buildId: string) => ["builds", buildId, "dockerfile"] as const,

  egressProfiles: ["egress", "profiles"] as const,
  egressRules: ["admin", "egress", "rules"] as const,

  adminOverview: ["admin", "overview"] as const,
  adminHealth: ["admin", "health"] as const,
  softwareInventory: ["admin", "software-inventory"] as const,
  adminHardwareTiers: ["admin", "hardware-tiers"] as const,
  myTeams: ["user", "teams"] as const,
  adminTeams: (organizationId: string) =>
    ["admin", "teams", organizationId] as const,
  adminTeamMembers: (teamId: string) =>
    ["admin", "team-members", teamId] as const,
  projectTeamRoles: (projectId: string) =>
    ["projects", projectId, "team-roles"] as const,
  adminSmtp: ["admin", "smtp"] as const,
  apiTokens: ["user", "api-tokens"] as const,
  attestations: ["user", "attestations"] as const,
  adminAttestations: ["admin", "attestations"] as const,
  componentTokens: ["admin", "component-tokens"] as const,
  serviceAccounts: ["admin", "service-accounts"] as const,
  projectOrganizationRoles: (projectId: string) =>
    ["projects", projectId, "organization-roles"] as const,
  adminHealthHistory: (days: number) =>
    ["admin", "health", "history", days] as const,
  adminSettings: ["admin", "settings"] as const,
  adminUsers: ["admin", "users"] as const,
  adminExecutions: ["admin", "executions"] as const,
  adminPods: ["admin", "pods"] as const,
  adminOrganizations: ["admin", "organizations"] as const,
  administeredOrganizations: ["administered-organizations"] as const,
  myCapabilities: ["my-capabilities"] as const,
  adminPlatformRoles: ["admin-platform-roles"] as const,
  adminUserPlatformRole: (userId: string) => ["admin-user-platform-role", userId] as const,
  adminOrganizationPolicy: (organizationId: string) => ["admin-organization-policy", organizationId] as const,
  adminOrganizationAdmins: (organizationId: string) =>
    ["admin-organization-admins", organizationId] as const,
  adminOrganizationMembers: (organizationId: string) =>
    ["admin", "organizations", organizationId, "members"] as const,
  adminAudit: ["admin", "audit"] as const,
  adminDataUsage: ["admin", "data-usage"] as const,
  adminRbacMatrix: ["admin", "rbac-matrix"] as const,
  adminStorageEndpoints: ["admin", "storage-endpoints"] as const,
  adminBackupStatus: ["admin", "backups", "status"] as const,
  adminBackupRuns: ["admin", "backups", "runs"] as const,
  adminModules: ["admin", "modules"] as const,
  adminBudgets: ["admin", "budgets"] as const,
  projectBudget: (projectId: string) =>
    ["projects", projectId, "budget"] as const,
  flows: (projectId: string) => ["projects", projectId, "flows"] as const,
  flowRuns: (flowId: string) => ["flows", flowId, "runs"] as const,
  flowRun: (runId: string) => ["flow-runs", runId] as const,
  datasetSnapshots: (datasetId: string) =>
    ["datasets", datasetId, "snapshots"] as const,
  snapshotChanges: (datasetId: string, snapshotId: string) =>
    ["datasets", datasetId, "snapshots", snapshotId, "changes"] as const,
};

/**
 * Refetch interval for collections that contain converging resources.
 *
 * `onyxia-lessons.md` records that "open service" actions must be tied to real
 * readiness signals rather than optimistic timing. So the UI polls while
 * anything in the list is still starting, and stops once everything has
 * settled, instead of running a fixed 5s timer forever like the previous UI's
 * `workspacesAutoRefreshTimer`.
 */
function pollWhilePending<T extends { status?: string }>(
  items: T[] | undefined,
): number | false {
  if (!items || items.length === 0) return false;
  const converging = items.some((item) => describeStatus(item.status).pending);
  return converging ? 4000 : false;
}

type Options<T> = Omit<
  UseQueryOptions<T, unknown, T, readonly unknown[]>,
  "queryKey" | "queryFn"
>;

/* -- platform -------------------------------------------------------------- */

export const useVersion = () =>
  useQuery({
    queryKey: qk.version,
    queryFn: platformApi.version,
    staleTime: 300_000,
  });

export const usePlatformOverview = () =>
  useQuery({
    queryKey: qk.platformOverview,
    queryFn: platformApi.overview,
    refetchInterval: 30_000,
  });

/** Interrogé régulièrement : un GPU loué s'arrête le soir, et un bandeau vert
 *  sur un service éteint est pire que pas de bandeau du tout. */
export const useAIServices = () =>
  useQuery({
    queryKey: qk.aiServices,
    queryFn: platformApi.aiServices,
    refetchInterval: 60_000,
  });

/** Rafraichi regulierement : un agent horaire travaille pendant que la page est
 *  ouverte, et un tableau fige donne l'impression qu'il ne fait rien. */
export const useAgents = () =>
  useQuery({
    queryKey: qk.agents,
    queryFn: platformApi.agents,
    refetchInterval: 30_000,
  });

export const useAgentRuns = (agentId: string | undefined) =>
  useQuery({
    queryKey: qk.agentRuns(agentId ?? ""),
    queryFn: () => platformApi.agentRuns(agentId as string),
    enabled: Boolean(agentId),
    refetchInterval: 30_000,
  });

/** Rafraichis comme les agents : un run avance pendant que la page est
 *  ouverte, et un pas qui attend une personne doit apparaitre sans recharger. */
export const useWorkflows = () =>
  useQuery({
    queryKey: qk.workflows,
    queryFn: platformApi.workflows,
    refetchInterval: 30_000,
  });

export const useWorkflowRuns = (workflowId: string | undefined) =>
  useQuery({
    queryKey: qk.workflowRuns(workflowId ?? ""),
    queryFn: () => platformApi.workflowRuns(workflowId as string),
    enabled: Boolean(workflowId),
    refetchInterval: 15_000,
  });

/** Les runs de plusieurs workflows a la fois, pour compter ce qui attend une
 *  personne sans ouvrir chaque workflow. Memes clefs que le detail, donc le
 *  cache est partage et une decision prise ici se voit la-bas. */
export function useWorkflowRunsAll(workflows: Workflow[]) {
  const results = useQueries({
    queries: workflows.map((workflow) => ({
      queryKey: qk.workflowRuns(workflow.id),
      queryFn: () => platformApi.workflowRuns(workflow.id),
      refetchInterval: 15_000,
    })),
  });
  const runs = results.flatMap((result, index) => {
    const workflow = workflows[index];
    return workflow
      ? (result.data ?? []).map((run) => ({ workflow, run }))
      : [];
  });
  return { runs, loading: results.some((result) => result.isLoading) };
}

/** Les equipes changent quand quelqu'un les modifie, pas toutes seules : pas
 *  de rafraichissement automatique, contrairement aux agents qui travaillent
 *  pendant que la page est ouverte. */
export const useAgentGovernance = () =>
  useQuery({ queryKey: qk.agentGovernance, queryFn: adminApi.agentGovernance });

export const useAgentTeams = () =>
  useQuery({ queryKey: qk.agentTeams, queryFn: platformApi.agentTeams });

export const useAgentMandates = (teamId: string | undefined) =>
  useQuery({
    queryKey: qk.agentMandates(teamId ?? ""),
    queryFn: () => platformApi.agentMandates(teamId as string),
    enabled: Boolean(teamId),
  });

export const useHardwareTiers = () =>
  useQuery({
    queryKey: qk.hardwareTiers,
    queryFn: platformApi.hardwareTiers,
    staleTime: 600_000,
  });

/** Le schema de classification de l'installation (ADR-061).
 *
 *  Charge une fois et garde longtemps : il change quand un administrateur
 *  l'edite, c'est-a-dire rarement. Chaque ecran qui affiche un dataset s'en
 *  sert pour deux choses - nommer le niveau avec le mot du client, et savoir
 *  s'il est reglemente - au lieu de refaire `classification === 'hds'`, qui
 *  rendait chaque ecran aveugle a tout niveau ajoute. */
export const useClassifications = () =>
  useQuery({
    queryKey: qk.classifications,
    queryFn: platformApi.classifications,
    staleTime: 600_000,
  });

/** Repond « ce niveau est-il reglemente ? » sans que l'ecran ait a connaitre
 *  le vocabulaire. Faux tant que le schema n'est pas charge : un ecran ne
 *  doit pas annoncer une protection qu'il n'a pas encore verifiee. */
export const useIsRegulated = () => {
  const schema = useClassifications();
  return (key: string | undefined) =>
    Boolean(schema.data?.items.some((level) => level.key === key && level.regulated));
};

/** Polled while the build is still running, so somebody watching a rebuild
 *  sees it progress rather than a frozen panel. */
export const useBuildLogs = (buildId: string | undefined, enabled = true) =>
  useQuery({
    queryKey: qk.buildLogs(buildId ?? ""),
    queryFn: () => environmentsApi.buildLogs(buildId as string),
    enabled: Boolean(buildId) && enabled,
    refetchInterval: ({ state }) => (state.data?.pending ? 4000 : false),
  });

export const useProjectVariables = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.projectVariables(projectId ?? ""),
    queryFn: () => projectVariablesApi.list(projectId as string),
    enabled: Boolean(projectId),
  });

export const useOrganizations = () =>
  useQuery({
    queryKey: qk.organizations,
    queryFn: platformApi.organizations,
    staleTime: 120_000,
  });

export const useMyOrganizations = () =>
  useQuery({
    queryKey: qk.myOrganizations,
    queryFn: platformApi.myOrganizations,
    staleTime: 120_000,
  });

/* -- projects -------------------------------------------------------------- */

export const useResourceMounts = (
  kind: "dataset" | "ontology" | "extract",
  id: string | undefined,
) =>
  useQuery({
    queryKey: qk.resourceMounts(kind, id ?? ""),
    queryFn: () => mountsApi[kind](id as string),
    enabled: Boolean(id),
  });

export const useProjects = (
  options?: Options<Awaited<ReturnType<typeof projectsApi.list>>>,
) => useQuery({ queryKey: qk.projects, queryFn: projectsApi.list, ...options });

export function useProject(projectId: string | undefined) {
  const query = useProjects({ enabled: Boolean(projectId) });
  return {
    ...query,
    data: projectId
      ? query.data?.find((project) => project.id === projectId)
      : undefined,
  };
}

export const useProjectDatasets = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.projectDatasets(projectId ?? ""),
    queryFn: () => projectsApi.datasets(projectId as string),
    enabled: Boolean(projectId),
  });

export const useProjectDatasources = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.projectDatasources(projectId ?? ""),
    queryFn: () => projectsApi.datasources(projectId as string),
    enabled: Boolean(projectId),
  });

export const useProjectOntologies = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.projectOntologies(projectId ?? ""),
    queryFn: () => projectsApi.ontologies(projectId as string),
    enabled: Boolean(projectId),
  });

export const useProjectExtracts = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.projectExtracts(projectId ?? ""),
    queryFn: () => projectsApi.extracts(projectId as string),
    enabled: Boolean(projectId),
  });

export const useProjectRepositories = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.projectRepositories(projectId ?? ""),
    queryFn: () => projectsApi.repositories(projectId as string),
    enabled: Boolean(projectId),
  });

export const useProjectFiles = (projectId: string | undefined, path: string) =>
  useQuery({
    queryKey: qk.projectFiles(projectId ?? "", path),
    queryFn: () => projectsApi.files(projectId as string, path),
    enabled: Boolean(projectId),
  });

/* -- workloads ------------------------------------------------------------- */

export function useWorkspaces(projectId: string | undefined) {
  return useQuery({
    queryKey: qk.workspaces(projectId),
    queryFn: () => workspacesApi.list(projectId),
    enabled: Boolean(projectId),
    refetchInterval: ({ state }) => pollWhilePending(state.data),
  });
}

export function useJobs(projectId: string | undefined) {
  return useQuery({
    queryKey: qk.jobs(projectId),
    queryFn: () => jobsApi.list(projectId),
    enabled: Boolean(projectId),
    refetchInterval: ({ state }) => pollWhilePending(state.data),
  });
}

export const useJobLogs = (jobId: string | undefined) =>
  useQuery({
    queryKey: qk.jobLogs(jobId ?? ""),
    queryFn: () => jobsApi.logs(jobId as string),
    enabled: Boolean(jobId),
  });

export const useCronJobs = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.cronJobs(projectId),
    queryFn: () => cronJobsApi.list(projectId),
    enabled: Boolean(projectId),
  });

export function useApps(projectId: string | undefined) {
  return useQuery({
    queryKey: qk.apps(projectId),
    queryFn: () => appsApi.list(projectId),
    enabled: Boolean(projectId),
    refetchInterval: ({ state }) => pollWhilePending(state.data),
  });
}

/** Polled while the application is still starting, so somebody watching a
 *  launch sees the dependency install progress rather than a frozen panel -
 *  the behaviour environment builds have always had. */
export const useAppLogs = (appId: string | undefined) =>
  useQuery({
    queryKey: qk.appLogs(appId ?? ""),
    queryFn: () => appsApi.logs(appId as string),
    enabled: Boolean(appId),
    refetchInterval: ({ state }) => (state.data?.pending ? 4000 : false),
  });

/** Who consulted an application, and when. The endpoint has always been there
 *  and no screen ever called it. */
export const useAppUsage = (appId: string | undefined) =>
  useQuery({
    queryKey: qk.appUsage(appId ?? ""),
    queryFn: () => appsApi.usage(appId as string),
    enabled: Boolean(appId),
  });

/** What the project actually consumed, in the unit a bill is written in. */
export const useProjectUsage = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.projectUsage(projectId ?? ""),
    queryFn: () => projectsApi.usage(projectId as string),
    enabled: Boolean(projectId),
  });

export const useAppRevisions = (appId: string | undefined) =>
  useQuery({
    queryKey: qk.appRevisions(appId ?? ""),
    queryFn: () => appsApi.revisions(appId as string),
    enabled: Boolean(appId),
  });

/** Interrogé tant que le workspace n'est pas prêt : c'est pendant l'attente que
 *  la question « où ça en est » se pose. */
export const useWorkspaceStartup = (
  workspaceId: string | undefined,
  enabled = true,
) =>
  useQuery({
    queryKey: qk.workspaceStartup(workspaceId ?? ""),
    queryFn: () => workspacesApi.startup(workspaceId as string),
    enabled: Boolean(workspaceId) && enabled,
    refetchInterval: ({ state }) => (state.data?.stuck ? false : 4000),
  });

export function useApis(projectId: string | undefined) {
  return useQuery({
    queryKey: qk.apis(projectId),
    queryFn: () => apisApi.list(projectId),
    enabled: Boolean(projectId),
    refetchInterval: ({ state }) => pollWhilePending(state.data),
  });
}

export const useProjectTokens = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.projectTokens(projectId ?? ""),
    queryFn: () => projectTokensApi.list(projectId as string),
    enabled: Boolean(projectId),
  });

export function useDashboards(projectId: string | undefined) {
  return useQuery({
    queryKey: qk.dashboards(projectId),
    queryFn: () => dashboardsApi.list(projectId),
    enabled: Boolean(projectId),
    refetchInterval: ({ state }) => pollWhilePending(state.data),
  });
}

export const useProductionApps = () =>
  useQuery({
    queryKey: qk.production,
    queryFn: productionApi.apps,
    refetchInterval: 30_000,
  });

/* -- data ------------------------------------------------------------------ */

/** The teams you belong to, for the owner selector. */
export const useMyTeams = () =>
  useQuery({ queryKey: qk.myTeams, queryFn: teamsApi.mine });

export const useDatasets = () =>
  useQuery({ queryKey: qk.datasets, queryFn: datasetsApi.list });

export const useOntologyAccess = (ontologyId: string | undefined) =>
  useQuery({
    queryKey: qk.ontologyAccess(ontologyId ?? ""),
    queryFn: () => ontologiesApi.ontologyAccess(ontologyId as string),
    enabled: Boolean(ontologyId),
  });

export const useExtractAccess = (extractId: string | undefined) =>
  useQuery({
    queryKey: qk.extractAccess(extractId ?? ""),
    queryFn: () => ontologiesApi.extractAccess(extractId as string),
    enabled: Boolean(extractId),
  });

export const useDatasourceAccess = (datasourceId: string | undefined) =>
  useQuery({
    queryKey: qk.datasourceAccess(datasourceId ?? ""),
    queryFn: () => datasourcesApi.access(datasourceId as string),
    enabled: Boolean(datasourceId),
  });

export const useDatasetAccess = (datasetId: string | undefined) =>
  useQuery({
    queryKey: qk.datasetAccess(datasetId ?? ""),
    queryFn: () => datasetsApi.access(datasetId as string),
    enabled: Boolean(datasetId),
  });

export const useDatasetObjects = (
  datasetId: string | undefined,
  prefix: string,
) =>
  useQuery({
    queryKey: qk.datasetObjects(datasetId ?? "", prefix),
    queryFn: () => datasetsApi.objects(datasetId as string, prefix),
    enabled: Boolean(datasetId),
  });

/** Measuring means listing the bucket, so the answer is kept for the session
 *  and the server keeps its own short cache on top. */
export const useDatasetUsage = (datasetId: string | undefined) =>
  useQuery({
    queryKey: qk.datasetUsage(datasetId ?? ""),
    queryFn: () => datasetsApi.usage(datasetId as string),
    enabled: Boolean(datasetId),
    staleTime: 10 * 60 * 1000,
    retry: false,
  });

export const useDatasources = () =>
  useQuery({ queryKey: qk.datasources, queryFn: datasourcesApi.list });

export const useDatasourceDefinitions = () =>
  useQuery({
    queryKey: qk.datasourceDefinitions,
    queryFn: datasourcesApi.definitions,
    staleTime: 600_000,
  });

export const useOntologies = () =>
  useQuery({ queryKey: qk.ontologies, queryFn: ontologiesApi.list });

export const useExtracts = () =>
  useQuery({ queryKey: qk.extracts, queryFn: ontologiesApi.allExtracts });

/** Asked only when an ontology is opened: the answer means listing the source
 *  bucket, which is seconds of work for a large study. */
export const useOntologyFreshness = (ontologyId: string | undefined) =>
  useQuery({
    queryKey: qk.ontologyFreshness(ontologyId ?? ""),
    queryFn: () => ontologiesApi.freshness(ontologyId as string),
    enabled: Boolean(ontologyId),
    staleTime: 5 * 60 * 1000,
  });

/** L'historique des scans : des lignes deja en base, sans aller voir le
 *  bucket - contrairement a la fraicheur. */
export const useOntologyScans = (ontologyId: string | undefined) =>
  useQuery({
    queryKey: qk.ontologyScans(ontologyId ?? ""),
    queryFn: () => ontologiesApi.scans(ontologyId as string),
    enabled: Boolean(ontologyId),
  });

export const useOntologyCompleteness = (ontologyId: string | undefined) =>
  useQuery({
    queryKey: qk.ontologyCompleteness(ontologyId ?? ""),
    queryFn: () => ontologiesApi.completeness(ontologyId as string),
    enabled: Boolean(ontologyId),
  });

export const useOntologyExtracts = (ontologyId: string | undefined) =>
  useQuery({
    queryKey: qk.ontologyExtracts(ontologyId ?? ""),
    queryFn: () => ontologiesApi.extracts(ontologyId as string),
    enabled: Boolean(ontologyId),
  });

export const useRepositories = () =>
  useQuery({ queryKey: qk.repositories, queryFn: repositoriesApi.list });

export const useSecrets = () =>
  useQuery({ queryKey: qk.secrets, queryFn: secretsApi.list });

/* -- environments ---------------------------------------------------------- */

export function useEnvironments(projectId?: string) {
  return useQuery({
    queryKey: qk.environments(projectId),
    queryFn: () => environmentsApi.list(projectId),
    refetchInterval: ({ state }) =>
      pollWhilePending(
        state.data?.map((item) => ({ status: item.latestStatus })),
      ),
  });
}

export const useBuilds = (projectId?: string) =>
  useQuery({
    queryKey: qk.builds(projectId),
    queryFn: () => environmentsApi.builds(projectId),
  });

export const useDockerfile = (buildId: string | undefined) =>
  useQuery({
    queryKey: qk.dockerfile(buildId ?? ""),
    queryFn: () => environmentsApi.dockerfile(buildId as string),
    enabled: Boolean(buildId),
  });

/* -- governance ------------------------------------------------------------ */

export const useEgressProfiles = () =>
  useQuery({
    queryKey: qk.egressProfiles,
    queryFn: egressApi.profiles,
    staleTime: 600_000,
  });

export const useEgressRules = () =>
  useQuery({ queryKey: qk.egressRules, queryFn: egressApi.adminList });

export const useProjectEgressRules = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.projectEgress(projectId ?? ""),
    queryFn: () => projectsApi.egressRules(projectId as string),
    enabled: Boolean(projectId),
  });

/* -- administration -------------------------------------------------------- */

export const useAdminOverview = () =>
  useQuery({
    queryKey: qk.adminOverview,
    queryFn: adminApi.overview,
    refetchInterval: 30_000,
  });

export const usePlatformSettings = () =>
  useQuery({ queryKey: qk.adminSettings, queryFn: adminApi.settings });

export const useAdminUsers = () =>
  useQuery({ queryKey: qk.adminUsers, queryFn: adminApi.users });

/** Platform health, polled so a condition that appears between two visits is
 *  still noticed. Failures are swallowed: an unreachable health endpoint must
 *  not itself render as a platform alert. */
export const usePlatformHealthHistory = (days: number, enabled: boolean) =>
  useQuery({
    queryKey: qk.adminHealthHistory(days),
    queryFn: () => adminApi.healthHistory(days),
    enabled,
    retry: false,
  });

export const useServiceAccounts = () =>
  useQuery({ queryKey: qk.serviceAccounts, queryFn: adminApi.serviceAccounts });

export const useComponentTokens = () =>
  useQuery({ queryKey: qk.componentTokens, queryFn: adminApi.componentTokens });

export const useApiTokens = () =>
  useQuery({ queryKey: qk.apiTokens, queryFn: platformApi.apiTokens });

export const useAttestations = () =>
  useQuery({ queryKey: qk.attestations, queryFn: platformApi.attestations });

export const useAdminAttestations = () =>
  useQuery({ queryKey: qk.adminAttestations, queryFn: adminApi.attestations });

export const useProjectOrganizationRoles = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.projectOrganizationRoles(projectId ?? ""),
    queryFn: () => projectOrganizationRolesApi.list(projectId ?? ""),
    enabled: Boolean(projectId),
  });

export const useSoftwareInventory = () =>
  useQuery({
    queryKey: qk.softwareInventory,
    queryFn: adminApi.softwareInventory,
    // Generated at build time: it cannot change while the page is open.
    staleTime: Infinity,
  });

export const usePlatformHealth = (enabled: boolean) =>
  useQuery({
    queryKey: qk.adminHealth,
    queryFn: adminApi.health,
    enabled,
    refetchInterval: 60_000,
    retry: false,
  });

export const useAdminExecutions = () =>
  useQuery({
    queryKey: qk.adminExecutions,
    queryFn: adminApi.executions,
    refetchInterval: 15_000,
  });

export const useAdminPods = () =>
  useQuery({
    queryKey: qk.adminPods,
    queryFn: adminApi.pods,
    refetchInterval: 15_000,
  });

export const useAdminOrganizations = () =>
  useQuery({
    queryKey: qk.adminOrganizations,
    queryFn: adminApi.organizations,
  });

export const useOrganizationMembers = (organizationId: string | undefined) =>
  useQuery({
    queryKey: qk.adminOrganizationMembers(organizationId ?? ""),
    queryFn: () => adminApi.organizationMembers(organizationId as string),
    enabled: Boolean(organizationId),
  });

/** Les organisations que cette personne administre, vide pour presque tout le
 *  monde. Ouvre l'entree Administration a qui n'est pas administrateur de la
 *  plateforme mais a ete nomme par une organisation. */
/** Ce que ce role peut creer. Tant que la reponse n'est pas la, rien n'est
 *  cache : le serveur refuse de toute facon, et un bouton qui clignote a
 *  chaque chargement est pire qu'un refus explique. */
export const useMyCapabilities = () =>
  useQuery({
    queryKey: qk.myCapabilities,
    queryFn: platformApi.myCapabilities,
    staleTime: 60_000,
  });

/** can('create-project') : vrai sauf refus explicite du serveur. */
export const useCan = () => {
  const capabilities = useMyCapabilities();
  return (capability: string) => capabilities.data?.capabilities?.[capability] !== false;
};

export const usePlatformRoles = () =>
  useQuery({ queryKey: qk.adminPlatformRoles, queryFn: adminApi.platformRoles });

export const useUserPlatformRole = (userId: string | undefined) =>
  useQuery({
    queryKey: qk.adminUserPlatformRole(userId ?? ""),
    queryFn: () => adminApi.userPlatformRole(userId as string),
    enabled: Boolean(userId),
  });

export const useAdministeredOrganizations = () =>
  useQuery({
    queryKey: qk.administeredOrganizations,
    queryFn: platformApi.administeredOrganizations,
    staleTime: 60_000,
  });

export const useOrganizationPolicy = (organizationId: string | undefined) =>
  useQuery({
    queryKey: qk.adminOrganizationPolicy(organizationId ?? ""),
    queryFn: () => adminApi.organizationPolicy(organizationId as string),
    enabled: Boolean(organizationId),
  });

export const useOrganizationAdmins = (organizationId: string | undefined) =>
  useQuery({
    queryKey: qk.adminOrganizationAdmins(organizationId ?? ""),
    queryFn: () => adminApi.organizationAdmins(organizationId as string),
    enabled: Boolean(organizationId),
  });

export const useAuditEvents = () =>
  useQuery({ queryKey: qk.adminAudit, queryFn: () => adminApi.audit() });

export const useDataUsage = () =>
  useQuery({ queryKey: qk.adminDataUsage, queryFn: adminApi.dataUsage });

export const useSmtp = () =>
  useQuery({ queryKey: qk.adminSmtp, queryFn: adminApi.smtp });

export const useAdminHardwareTiers = () =>
  useQuery({
    queryKey: qk.adminHardwareTiers,
    queryFn: adminApi.hardwareTiers,
  });

/** Every team of every organization, flattened for a picker.
 *
 *  Teams are listed per organization because that is where they live, and a
 *  screen granting an asset to one needs them all in a single list. The label
 *  carries the organization because two of them may each have a team called
 *  "imagerie", and a grant to the wrong one is invisible afterwards. */
export function useAllTeams() {
  const organizations = useOrganizations();
  const results = useQueries({
    queries: (organizations.data ?? []).map((organization) => ({
      queryKey: qk.adminTeams(organization.id),
      queryFn: () => adminApi.teams(organization.id),
    })),
  });
  const data = results.flatMap((result, index) => {
    const organization = (organizations.data ?? [])[index];
    return (result.data ?? []).map((item) => ({
      id: item.id,
      name: item.name,
      organizationName: organization?.name ?? "",
    }));
  });
  return {
    data,
    isLoading:
      organizations.isLoading || results.some((result) => result.isLoading),
  };
}

export const useAdminTeams = (organizationId: string) =>
  useQuery({
    queryKey: qk.adminTeams(organizationId),
    queryFn: () => adminApi.teams(organizationId),
    // Sans organisation choisie il n'y a rien a demander : une requete
    // avec un identifiant vide ramenerait les equipes de personne.
    enabled: Boolean(organizationId),
  });

export const useAdminTeamMembers = (teamId: string) =>
  useQuery({
    queryKey: qk.adminTeamMembers(teamId),
    queryFn: () => adminApi.teamMembers(teamId),
    enabled: Boolean(teamId),
  });

export const useProjectTeamRoles = (projectId: string) =>
  useQuery({
    queryKey: qk.projectTeamRoles(projectId),
    queryFn: () => projectTeamRolesApi.list(projectId),
    enabled: Boolean(projectId),
  });

export const useRbacMatrix = () =>
  useQuery({ queryKey: qk.adminRbacMatrix, queryFn: adminApi.rbacMatrix });
export const useStorageCapacity = () =>
  useQuery({
    queryKey: qk.adminStorageCapacity,
    queryFn: adminApi.storageCapacity,
    refetchInterval: 60_000,
  });
export const useRbacPolicy = () =>
  useQuery({ queryKey: qk.adminRbacPolicy, queryFn: adminApi.rbacPolicy });
// Les roles attribuables changent quand un administrateur edite la matrice,
// c'est-a-dire rarement, et ils sont lus par chaque ecran de membres.
export const useAssignableRoles = () =>
  useQuery({
    queryKey: qk.assignableRoles,
    queryFn: platformApi.assignableRoles,
    staleTime: 60_000,
  });

export const useStorageEndpoints = () =>
  useQuery({
    queryKey: qk.adminStorageEndpoints,
    queryFn: adminApi.storageEndpoints,
  });

export const useBackupStatus = () =>
  useQuery({ queryKey: qk.adminBackupStatus, queryFn: adminApi.backupStatus });

export const useBackupRuns = () =>
  useQuery({
    queryKey: qk.adminBackupRuns,
    queryFn: adminApi.backupRuns,
    refetchInterval: ({ state }) => pollWhilePending(state.data),
  });

export const useModules = () =>
  useQuery({
    queryKey: qk.adminModules,
    queryFn: adminApi.modules,
    staleTime: 600_000,
  });

/* -- budgets --------------------------------------------------------------- */

export const useBudgets = () =>
  useQuery({ queryKey: qk.adminBudgets, queryFn: adminApi.budgets });

export const useProjectBudget = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.projectBudget(projectId ?? ""),
    queryFn: () => projectsApi.budget(projectId as string),
    enabled: Boolean(projectId),
  });

/* -- flows ----------------------------------------------------------------- */

export const useFlows = (projectId: string | undefined) =>
  useQuery({
    queryKey: qk.flows(projectId ?? ""),
    queryFn: () => flowsApi.list(projectId as string),
    enabled: Boolean(projectId),
  });

export const useFlowRuns = (flowId: string | undefined) =>
  useQuery({
    queryKey: qk.flowRuns(flowId ?? ""),
    queryFn: () => flowsApi.runs(flowId as string),
    enabled: Boolean(flowId),
    // A run in flight is advanced by a scheduler on the server, so the list
    // only becomes true again by asking. Polled on the run's own status
    // rather than through describeStatus: that one reads "running" as a
    // settled state - correct for a workspace, which stays running, and
    // wrong for a run, which is on its way somewhere.
    refetchInterval: ({ state }) =>
      (state.data ?? []).some((run) => run.status === "running") ? 5000 : false,
  });

export const useFlowRun = (runId: string | undefined) =>
  useQuery({
    queryKey: qk.flowRun(runId ?? ""),
    queryFn: () => flowsApi.run(runId as string),
    enabled: Boolean(runId),
    refetchInterval: ({ state }) => (state.data?.run.status === "running" ? 5000 : false),
  });

/* -- dataset snapshots ----------------------------------------------------- */

export const useDatasetSnapshots = (datasetId: string | undefined) =>
  useQuery({
    queryKey: qk.datasetSnapshots(datasetId ?? ""),
    queryFn: () => datasetsApi.snapshots(datasetId as string),
    enabled: Boolean(datasetId),
  });

/** The drift between a snapshot and the bucket as it stands now.
 *
 *  Not fetched until asked for: it lists the whole bucket, which on a dataset
 *  of a hundred thousand objects is a minute of work nobody requested. */
export const useSnapshotChanges = (
  datasetId: string | undefined,
  snapshotId: string | undefined,
) =>
  useQuery({
    queryKey: qk.snapshotChanges(datasetId ?? "", snapshotId ?? ""),
    queryFn: () => datasetsApi.snapshotChanges(datasetId as string, snapshotId as string),
    enabled: Boolean(datasetId && snapshotId),
    staleTime: 0,
    gcTime: 0,
  });

/** Invalidates every query under a key prefix. */
export function useInvalidate() {
  const client = useQueryClient();
  return (...keys: readonly (readonly unknown[])[]) => {
    for (const key of keys) void client.invalidateQueries({ queryKey: key });
  };
}
