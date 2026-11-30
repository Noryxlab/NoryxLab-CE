/**
 * Domain types, mirrored from the Go structs in `backend/internal/domain`
 * and the handler response shapes. Kept hand-written rather than generated
 * because `api/openapi.yaml` currently documents 3 of the ~150 endpoints;
 * when the spec catches up (roadmap phase 5, "freeze API surface"), this
 * file is the natural thing to replace with generated output.
 */

export interface ListResponse<T> {
  items: T[] | null;
}

export type OwnerType = 'user' | 'organization';
/** Who an asset may be granted to.
 *
 *  Wider than OwnerType on purpose: a team can hold a grant but cannot own
 *  anything, because ownership carries the right to give the asset away and a
 *  team has no one to answer for that. */
export type GrantSubjectType = OwnerType | 'team';
export type AccessRole = 'reader' | 'writer' | 'admin';
/** Le role tel qu'une liste de permissions le renvoie : les memes, plus le
 *  proprietaire, que le serveur pose en tete et qui ne se retire pas. */
export type GrantedRole = AccessRole | 'owner';
export type ProjectRole = 'viewer' | 'editor' | 'admin';

/** Une charge portee par un projet, telle que la suppression la detruirait. */
export interface ProjectWorkload {
  kind: 'workspace' | 'app' | 'job';
  id: string;
  name: string;
  status?: string;
}

export interface Project {
  id: string;
  name: string;
  description: string;
  ownerType: OwnerType | '';
  ownerId: string;
  /** What a screen shows for the owner: a username, or an organization's name
   *  rather than its identifier. Resolved by the platform, because a member
   *  who is not an administrator cannot list organizations to resolve it. */
  ownerName?: string;
  canManageOwner?: boolean;
  /** The caller's effective role, personal and organization grants combined. */
  role?: ProjectRole | '';
  /** Whether the caller may change membership. Decided by the backend, which
   *  is also the thing that enforces it. */
  canManageMembers?: boolean;
  /** Volume every workspace of this project gets, as a Kubernetes quantity.
   *  Absent means the project follows the platform default. */
  workspaceStorageSize?: string;
  createdAt: string;
  updatedAt: string;
  lastActivityAt: string;
  runningApps: number;
  runningJobs: number;
  runningWorkspaces: number;
  /** True when this row is on your screen only because you administer the
   *  platform - you hold no grant on it. */
  adminVisible?: boolean;
}

export interface ProjectMember {
  userId: string;
  role: ProjectRole;
  /** The owner's access comes from ownership, not from a grant: it is
   *  transferred, never revoked, so a screen must not offer to remove it. */
  owner?: boolean;
  email?: string;
  displayName?: string;
}

export interface Workspace {
  id: string;
  projectId: string;
  kind: string;
  name: string;
  image: string;
  podName: string;
  serviceName: string;
  pvcName: string;
  pvcClass: string;
  pvcSize: string;
  pvcMountPath: string;
  cpu: string;
  memory: string;
  status: string;
  accessUrl: string;
  /** Qui l'a lance, donc de qui les droits l'ont rempli : un workspace se
   *  monte pour une seule personne, et la porte demande le meme droit. */
  ownerUserId?: string;
  /** Ce que le projet attache et que cette personne n'a pas eu. Rendu par le
   *  lancement seulement, le seul moment ou quelqu'un regarde. */
  withheld?: string[];
  /** Jusqu'ou ce workspace atteint le reseau. Rendu par le lancement
   *  seulement : un workspace ferme est un workspace ou pip, apt et un clone
   *  depuis une forge publique echouent, et l'apprendre d'une commande en
   *  echec fait lire un controle voulu comme une plateforme cassee. */
  egressProfile?: string;
  /** Les datasets que cette session lit sans pouvoir les ecrire, alors que la
   *  personne en a le droit : la regle de co-montage les a passes en lecture
   *  seule parce que la session monte aussi de la donnee reglementee. Dit au
   *  lancement, sinon la premiere nouvelle est une ecriture refusee dans un
   *  dossier qui est le sien. */
  readOnlyMounts?: string[];
  createdAt: string;
}

export interface Job {
  id: string;
  projectId: string;
  name: string;
  image: string;
  /** The digest the tag resolved to when this run started. It is what makes a
   *  replay a replay: a tag designates whatever it designates today, and the
   *  nightly rebuild moves it. */
  imageDigest?: string;
  command: string[] | null;
  args: string[] | null;
  jobName: string;
  hardwareTier?: string;
  ownerUserId?: string;
  status: string;
  createdAt: string;
  completedAt?: string | null;
  resultAvailable: boolean;
  /** What this run read and which code it executed, recorded as it started. */
  datasets?: JobDataset[];
  extracts?: string[];
  repositories?: JobRepository[];
  /** The job this one replays, empty for a first run. */
  rerunOf?: string;
  /** How a replay differs from what it replays, in words. Empty on a replay
   *  that is faithful, absent on a run that is not a replay - and the two are
   *  not the same thing, which is why a screen must not render one as the
   *  other. */
  divergences?: string[];
}

export interface JobDataset {
  id: string;
  name: string;
  bucket?: string;
  prefix?: string;
  readOnly: boolean;
  /** Why it was read-only when the person could have written to it. The
   *  value that matters is 'regulated-co-mount': the run also mounted
   *  regulated data, so the co-mount rule demoted this one (ADR-055). Absent
   *  when the reason is simply the person's own right. */
  readOnlyReason?: string;
}

export interface JobRepository {
  name: string;
  url: string;
  ref?: string;
  /** The commit the clone actually landed on. Empty when it could not be
   *  resolved, which a screen says rather than showing a blank. */
  commit?: string;
}

export interface CronJob {
  id: string;
  projectId: string;
  name: string;
  /** Underlying Kubernetes CronJob name. */
  cronJobName: string;
  schedule: string;
  timeZone: string;
  /** A suspended schedule stays declared but produces no run. */
  suspended: boolean;
  image: string;
  createdAt: string;
}

export interface App {
  id: string;
  projectId: string;
  ownerUserId: string;
  /** Who answers for it, which is not the same question as who launched it:
   *  an app outlives the person who started it. */
  ownerType?: string;
  ownerId?: string;
  kind: string;
  name: string;
  slug: string;
  image: string;
  command: string[] | null;
  args: string[] | null;
  port: number;
  podName: string;
  serviceName: string;
  /** The machine size it was launched on. On the wire since apps got tiers,
   *  and missing from this type until 2026-11-23 - so the interface could not
   *  show what an application runs on, and finding out meant reading the
   *  database. */
  hardwareTier?: string;
  status: string;
  accessUrl: string;
  accessMode: string;
  allowedUsers?: string[];
  allowedOrganizations?: string[];
  createdAt: string;
  healthMessage?: string;
  /** The image the running pod actually started from, read from the pod on
   *  every listing and never stored - a fact about what is running, so a
   *  stored copy could only be wrong. Absent when the app is stopped: there
   *  is no pod to ask. */
  imageDigest?: string;
  restartCount: number;
  startedAt?: string | null;
  published: boolean;
  activeRevision?: number;
  publishedAt?: string | null;
}

export interface AppRevision {
  id: string;
  appId: string;
  number: number;
  snapshot: App;
  publishedBy: string;
  publishedAt: string;
  active: boolean;
}

/** Who consulted an application, and when.
 *
 *  This was declared by hand and never met its endpoint: it named `views`,
 *  `uniqueUsers` and `lastAccessedAt` while the API answers `totalViews`,
 *  `identifiedVisitors` and `lastViewedAt`. Nothing rendered, so nobody wired
 *  it, so nobody noticed - a type that lies is worse than no type. */
export interface AppUsageVisitor {
  userId: string;
  views: number;
  lastViewAt: string;
}

export interface AppUsageDay {
  date: string;
  views: number;
}

export interface AppUsage {
  appId: string;
  periodDays: number;
  totalViews: number;
  identifiedVisitors: number;
  anonymousViews: number;
  lastViewedAt?: string | null;
  visitors: AppUsageVisitor[];
  daily: AppUsageDay[];
}

/** Le niveau de sensibilite d'un dataset, dans le vocabulaire que
 *  l'installation a declare. Une chaine et non une union : les niveaux sont
 *  les mots du client, et les figer ici ferait exactement ce qu'ADR-061
 *  corrige - remplacer un vocabulaire fige par un autre. */
export type DatasetClassification = string;

/** Un niveau declare par l'installation. `regulated` est la seule propriete
 *  que la plateforme applique ; le reste nomme. */
export type ClassificationLevel = {
  key: string;
  label: string;
  regulated: boolean;
  description: string;
  position: number;
};
export type DatasetProvider = 'minio' | 's3' | string;

export interface Dataset {
  id: string;
  ownerUserId: string;
  ownerType: OwnerType | '';
  ownerId: string;
  /** What a screen shows: an organization is stored by its identifier, which
   *  reads as nothing at all on a list. */
  ownerName?: string;
  name: string;
  description: string;
  bucket: string;
  prefix: string;
  provider: DatasetProvider;
  classification: DatasetClassification;
  endpoint?: string;
  region?: string;
  accessRole?: AccessRole;
  createdAt: string;
  updatedAt: string;
  /** True when this row is on your screen only because you administer the
   *  platform - you hold no grant on it. */
  adminVisible?: boolean;
}

export interface DatasetAccess {
  datasetId: string;
  userId?: string;
  subjectType: GrantSubjectType;
  subjectId: string;
  /** Qui porte cet identifiant. Resolu par le serveur : l'ecran affichait
   *  l'identifiant brut, donc verifier qui accede a un dataset de sante
   *  revenait a lire quatre UUID et a savoir lequel etait lequel. */
  subjectName?: string;
  role: AccessRole;
  createdAt: string;
  updatedAt: string;
}

export interface StorageObject {
  key: string;
  name?: string;
  size: number;
  lastModified: string;
  isPrefix?: boolean;
  contentType?: string;
}

export interface Datasource {
  ownerType?: string;
  ownerId?: string;
  ownerName?: string;
  id: string;
  ownerUserId: string;
  name: string;
  type: string;
  source: string;
  host: string;
  port: number;
  database: string;
  username: string;
  passwordSecret: string;
  sslMode: string;
  serviceDefinitionId?: string;
  image?: string;
  dockerfile?: string;
  system: boolean;
  status?: string;
  podName?: string;
  serviceName?: string;
  pvcName?: string;
  storageSize?: string;
  hardwareTier?: string;
  statusReason?: string;
  statusMessage?: string;
  restartCount?: number;
  startedAt?: string;
  attachedProjectIds?: string[];
  createdAt: string;
  updatedAt: string;
}

export interface DatasourceDefinition {
  id: string;
  name: string;
  type: string;
  image: string;
  dockerfile: string;
  system: boolean;
  description: string;
  defaultPort: number;
}

export interface Ontology {
  id: string;
  ownerUserId: string;
  ownerType: OwnerType | '';
  ownerId: string;
  ownerName?: string;
  name: string;
  description: string;
  sourceType: string;
  sourceId: string;
  sourceName: string;
  inferenceProfile: string;
  status: string;
  manifest: unknown;
  accessRole?: AccessRole;
  createdAt: string;
  updatedAt: string;
  /** True when this row is on your screen only because you administer the
   *  platform - you hold no grant on it. */
  adminVisible?: boolean;
}

export interface OntologyAccess {
  ontologyId: string;
  userId?: string;
  subjectType: GrantSubjectType;
  subjectId: string;
  /** Qui porte cet identifiant, resolu pour l'affichage : une liste d'UUID
   *  est une liste que personne ne verifie. */
  subjectName?: string;
  role: GrantedRole;
  createdAt: string;
  updatedAt: string;
}

export interface Repository {
  id: string;
  ownerUserId: string;
  name: string;
  url: string;
  defaultRef: string;
  authSecretName?: string;
  authType: string;
  /** What this repository's token can do beyond cloning, most alarming first.
   *  Empty when the provider does not say - a fine-grained GitHub token
   *  reports nothing, and silence is not evidence of anything. */
  tokenExcessScopes?: string[];
  gitAuthorName?: string;
  gitAuthorEmail?: string;
  reachable: boolean;
  validationError?: string;
  lastValidatedAt?: string | null;
  createdAt: string;
  updatedAt: string;
}

export interface Secret {
  id: string;
  userId: string;
  name: string;
  type: string;
  expiresAt?: string | null;
  createdAt: string;
  updatedAt: string;
}

export interface EnvironmentRevision {
  /** What a person refers to: revision 3 of "training", not a449755a. Counted
   *  per environment, oldest first, so a pinned revision keeps its meaning. */
  number: number;
  buildId: string;
  jobName: string;
  status: string;
  /** The last thing the build said before it failed, kept by the platform
   *  because the pod that said it is gone within the hour. */
  failureReason?: string;
  gitRepository: string;
  gitRef: string;
  dockerfilePath: string;
  contextPath: string;
  destinationImage: string;
  /** The commit the ref pointed at when this revision was built, and the
   *  digest the registry gave the image. A branch name and a tag both move;
   *  these do not. Absent when the platform could not establish them - which
   *  is displayed as unknown, never smoothed over. */
  commitSha?: string;
  imageDigest?: string;
  createdAt: string;
}

export interface Environment {
  /** What the registry found in this environment's image. Absent when the
   *  registry does not scan - an empty report must never read as a clean
   *  one, so the screen shows nothing rather than zero. */
  vulnerabilities?: {
    // 'scanned' is the only status whose counts mean anything. 'unscanned' and
    // 'unavailable' both carry zeros, and rendering them as zero findings is
    // the bug this field exists to prevent.
    status: 'scanned' | 'unscanned' | 'unavailable';
    detail?: string;
    critical: number;
    high: number;
    medium: number;
    low: number;
    unknown: number;
    total: number;
    severity?: string;
    scannedAt?: string;
  };
  id: string;
  projectId: string;
  name: string;
  category: string;
  /** What somebody gets when they launch it, in one word: notebook, editor,
   *  r, desktop, or runtime for an image with nothing to open. Declared by
   *  the platform, which is the only thing that knows - an image name is not
   *  a shape, and reading one off the other in this interface would put that
   *  knowledge in a second place. */
  shape?: string;
  workspaceIdes: string[] | null;
  destinationImage: string;
  latestBuildId: string;
  latestStatus: string;
  latestGitRepository: string;
  latestGitRef: string;
  latestDockerfilePath: string;
  latestImageSizeGiB?: string;
  updatedAt: string;
  revisions: EnvironmentRevision[] | null;
}

export interface Build {
  id: string;
  projectId: string;
  gitRepository: string;
  gitRef: string;
  dockerfilePath: string;
  dockerfileContent?: string;
  contextPath: string;
  destinationImage: string;
  jobName: string;
  status: string;
  createdAt: string;
}

export interface HardwareTier {
  id: string;
  name: string;
  description?: string;
  cpuLimit: string;
  memoryLimit: string;
  ephemeralStorageLimit: string;
  default: boolean;
}

/** What an administrator edits. Requests never reach the tier list a user
 *  picks from: they are how the cluster is packed, not what the machine can
 *  do. */
/** What an account owns personally, by name. Listed rather than counted: an
 *  administrator deciding who inherits a project needs to know which one. */
/** What a project may run at the same time. 0 on a dimension means no limit -
 *  which is what every project has until somebody sets one. */
export interface ProjectQuota {
  projectId: string;
  maxVcpu: number;
  maxMemoryGib: number;
  maxWorkspaces: number;
  maxJobs: number;
}

/** What it is running now. Always read together with the quota: a limit
 *  without the current usage says nothing about whether anything can start. */
export interface ProjectQuotaUsage {
  vcpu: number;
  memoryGib: number;
  workspaces: number;
  jobs: number;
}

export interface ProjectQuotaState {
  quota: ProjectQuota;
  usage: ProjectQuotaUsage;
  limited: boolean;
}

/** What a project consumed over a window. vCPU-hours is the number that means
 *  something across machines of different sizes: two cores for three hours is
 *  six. */
export interface UsageTotal {
  projectId: string;
  from: string;
  to: string;
  vcpuHours: number;
  memoryGibHours: number;
  /** How many measurements the total rests on: three samples and a month of
   *  them should not read the same. */
  samples: number;
  peakVcpu: number;
  peakMemoryGib: number;
}

export interface UsageSample {
  projectId: string;
  at: string;
  vcpu: number;
  memoryGib: number;
  workspaces: number;
  jobs: number;
  apps?: number;
}

export interface OwnedResources {
  projects?: string[];
  datasets?: string[];
  ontologies?: string[];
  apps?: string[];
  datasources?: string[];
  repositories?: string[];
  extracts?: string[];
}

export interface SmtpSettings {
  host: string;
  port: string;
  from: string;
  fromDisplayName: string;
  replyTo: string;
  user: string;
  auth: boolean;
  starttls: boolean;
  ssl: boolean;
  /** Whether a password is stored. The password itself never comes back. */
  passwordSet: boolean;
}

export interface SmtpState {
  settings: SmtpSettings;
  /** A host and a sender: what it takes for the platform to actually send. */
  configured: boolean;
  /** How long an emailed password link stays valid, in hours. Read from the
   *  platform rather than written into the copy: a translated string that
   *  names its own number goes stale the day an operator changes the setting,
   *  and then the screen is telling the reader something untrue. */
  passwordLinkLifetimeHours?: number;
}

export interface AdminHardwareTier extends HardwareTier {
  cpuRequest: string;
  memoryRequest: string;
  ephemeralStorageRequest: string;
  position: number;
}

export interface EgressRule {
  id: string;
  projectId: string;
  requesterId: string;
  subjectType: OwnerType;
  subjectId: string;
  profile: string;
  destination: string;
  port: number;
  protocol: string;
  workloadTypes: string[] | null;
  justification: string;
  status: string;
  reviewerId: string;
  decisionNote: string;
  expiresAt?: string | null;
  createdAt: string;
  updatedAt: string;
}

export interface EgressProfile {
  id: string;
  name: string;
  description: string;
  default: boolean;
  hdsAllowed: boolean;
  adminOnly: boolean;
}

export interface StorageEndpoint {
  id: string;
  name: string;
  provider: string;
  endpoint: string;
  region: string;
  classification: string;
  purpose: string;
  useSSL: boolean;
  defaultBackup: boolean;
  defaultDataset: boolean;
  status: string;
  statusMessage?: string;
  lastCheckedAt?: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
}

/** Parsed contents of BackupRun.report, which the API returns as a JSON
 *  string. `warnings` is where an incomplete backup declares itself. */
export interface BackupReport {
  bytes?: number;
  status?: string;
  warnings?: string[];
  objectKey?: string;
  manifestSha256?: string;
}

export interface BackupRun {
  id: string;
  status: string;
  createdBy: string;
  bucket: string;
  prefix: string;
  objectKey: string;
  report?: string;
  error?: string;
  startedAt: string;
  endedAt?: string | null;
}

export interface BackupConfigStatus {
  configured: boolean;
  bucket?: string;
  prefix?: string;
  region?: string;
  endpoint?: string;
  updatedAt?: string | null;
}

export interface AuditEvent {
  id: string;
  occurredAt: string;
  actorUserId: string;
  actorIp: string;
  actorUserAgent: string;
  action: string;
  resourceType: string;
  resourceId: string;
  projectId?: string;
  outcome: string;
  errorCode?: string;
  details?: Record<string, unknown>;
}

export interface PlatformUser {
  id: string;
  username: string;
  email: string;
  enabled: boolean;
  firstName?: string;
  lastName?: string;
  /** L'organisation a laquelle le compte appartient, vide quand il n'en a
   *  aucune - un compte de service, typiquement. */
  organization?: string;
  /** Premiere connexion reussie, avec la derniere plus bas : "vu" devient une
   *  duree, et c'est ce qui distingue un compte jamais connecte d'un compte vu
   *  une fois, il y a longtemps. */
  firstSeenAt?: string;
  /** Toutes les organisations, quand l'annuaire en donne plusieurs : la
   *  precedente est la premiere trouvee, gardee pour ce qui la lit encore. */
  organizations?: string[];
  /** Les equipes auxquelles la personne appartient, nommees et pas comptees :
   *  "2 equipes" a cote d'un nom ne dit rien sur quoi agir. */
  teams?: string[];
  /** Vrai pour un compte qui peut agir sur le travail de tout le monde.
   *
   *  Determine par le role de realm et le compte d'amorcage, qui sont les deux
   *  voies de l'edition Community. Une edition Enterprise peut l'accorder par
   *  un role personnalise que ceci ne voit pas : le marqueur affirme
   *  "administrateur", jamais "pas administrateur". */
  administrator?: boolean;
  /** A principal that is not a person. The audit treats it like any other
   *  actor; a screen that let a reader mistake it for a colleague would not. */
  serviceAccount?: boolean;
  /** Derniere connexion reussie, absente quand le compte ne s'est jamais
   *  connecte - ce qui est une reponse, et souvent la plus interessante :
   *  l'annuaire dit qui a le droit d'entrer, la plateforme dit qui est entre.
   *
   *  Pas de compteur a cote : sur une ligne qui nomme une personne, "8
   *  connexions" repond a une question que cet ecran ne pose pas. Le volume
   *  est dans le rapport d'activite, agrege, ou il est le sujet. */
  lastSeenAt?: string;
}

/** Une equipe : un groupe de personnes a l'interieur d'une organisation.
 *
 * L'unite dans laquelle le travail est reellement organise, entre les deux que
 * la plateforme savait deja nommer. Une organisation est un fait d'identite
 * porte par l'annuaire ; une personne est un droit accorde projet par projet.
 * Ni l'un ni l'autre ne decrit cinq personnes sur la meme etude.
 */
/** Ce qu'une equipe a consomme.
 *
 * La consommation est echantillonnee par projet et jamais par personne : ce
 * chiffre est donc une attribution, pas une mesure. Un projet atteint par deux
 * equipes est credite en entier a chacune, et le recouvrement est publie
 * plutot que divise - couper en deux inventerait une precision que personne
 * n'a mesuree.
 */
export interface TeamUsageRow {
  teamId: string;
  teamName: string;
  members: number;
  projects: number;
  /** Combien de ses projets une autre equipe atteint aussi. */
  sharedProjects: number;
  vcpuHours: number;
  memoryGibHours: number;
  peakVcpu: number;
  /** Sur combien de mesures le total repose. */
  samples: number;
}

export interface TeamUsageReport {
  from: string;
  to: string;
  rows: TeamUsageRow[];
  /** Ce que la plateforme a reellement consomme. */
  platformVcpuHours: number;
  /** La somme des lignes : superieure au total plateforme des que des equipes
   *  partagent des projets. */
  attributedVcpuHours: number;
  /** Ce qu'aucune equipe n'atteint - detenu en propre, ou par une organisation. */
  unattributedVcpuHours: number;
}

export interface Team {
  id: string;
  organizationId: string;
  name: string;
  description?: string;
  organizationName?: string;
  /** Rempli par les listes, pour qu'un ecran n'ait pas a demander par ligne. */
  memberCount?: number;
  createdAt: string;
  updatedAt: string;
}

export interface TeamMember {
  teamId: string;
  userId: string;
  /** Conservee quand la personne est rajoutee : elle repond depuis quand
   *  celle-ci beneficie de ce que l'equipe accorde. */
  joinedAt: string;
}

/** Un octroi a une equipe sur un projet.
 *
 * Le nom est resolu par le serveur : un tableau d'octrois qui montre des
 * identifiants est un tableau qu'un administrateur ne peut pas auditer.
 */
export interface ProjectTeamRole {
  teamId: string;
  teamName?: string;
  role: string;
}

export interface Organization {
  id: string;
  name: string;
  alias: string;
  enabled: boolean;
}

/** Un membre d'organisation, tel que l'annuaire le renvoie.
 *
 *  Le champ s'appelle `id` et non `userId` : le type declarait `userId`, que
 *  la reponse ne porte pas, donc la suppression partait vers
 *  `.../members/undefined`. La ligne s'affichait quand meme - elle retombe sur
 *  le nom d'utilisateur - et seule l'action echouait, sur un message qui
 *  parlait de l'organisation. */
export interface OrganizationMember {
  id: string;
  username?: string;
  email?: string;
  enabled?: boolean;
}

export interface PodInfo {
  name: string;
  namespace?: string;
  status: string;
  cpu?: string;
  memory?: string;
  projectId?: string;
  kind?: string;
  createdAt?: string;
}

export interface Execution {
  id: string;
  kind: string;
  name: string;
  projectId: string;
  /** Resolved server-side, so the UI does not need to join against projects. */
  projectName: string;
  runtimeName: string;
  status: string;
  createdAt: string;
}

export interface WorkloadMetrics {
  pods: number;
  running: number;
  pending: number;
  cpuRequestMillicores: number;
  memoryRequestBytes: number;
}

export interface AdminOverview {
  counts: {
    active: number;
    apps: number;
    builds: number;
    datasets: number;
    jobs: number;
    projects: number;
    users: number;
    workspaces: number;
  };
  workloadMetrics: WorkloadMetrics;
}

export interface PlatformOverview {
  counts: {
    active: number;
    datasets: number;
    projects: number;
    users: number;
  };
  sampledAt: string;
  /** Quand la passe nocturne a pris la mesure. Absent tant qu'aucune n'a
   *  tourne : un chiffre sans date se lit comme un chiffre d'aujourd'hui. */
  storageMeasuredAt?: string | null;
  storage: {
    bytes: number;
    datasetsMeasured: number;
    datasetsTotal: number;
    /** Pas encore mesurés : la première nuit, ou un dataset créé depuis la
     *  dernière passe. Distinct d'une panne, et distinct d'un total nul. */
    datasetsPending?: number;
    /** Non comptés parce qu'ils n'ont pas répondu. Autre fait, autre remède. */
    datasetsUnreadable?: number;
  };
  workloadMetrics: WorkloadMetrics;
}

export interface AdminInventory {
  datasets: Dataset[];
  projects: Project[];
  users: PlatformUser[];
}

export interface DataUsageNode {
  id: string;
  kind: string;
  label: string;
  subLabel: string;
  class: string;
}

/** Le croisement d'empreintes d'ADR-060 : ce qu'une passe de nuit a trouve.
 *  `identical` est une affirmation (meme ETag, donc memes octets pour un envoi
 *  en une seule partie), `probable` un rapprochement sur la taille exacte et
 *  le nom de fichier - la forme qu'a une copie en plusieurs parties. */
export interface RegulatedCopy {
  regulatedPath: string;
  openPath: string;
  size: number;
  confidence: 'identical' | 'probable';
}

export interface RegulatedCopyFinding {
  regulatedDatasetId: string;
  regulatedDatasetName: string;
  openDatasetId: string;
  openDatasetName: string;
  projectId: string;
  identical: number;
  probable: number;
  totalSize: number;
  copies: RegulatedCopy[];
}

export interface RegulatedCopyScanReport {
  pairsCompared: number;
  pairsSkipped: number;
  findings: RegulatedCopyFinding[];
}

/** Ce qu'une personne a depose pour dire qu'elle a ete formee a manipuler de
 *  la donnee confidentielle. Le statut est calcule par la plateforme, pas
 *  stocke : un document n'expire pas en etant ecrit, il expire quand la date
 *  passe. `undated` n'est pas « valable pour toujours », c'est « personne n'a
 *  dit », et les deux se lisent differemment. */
export interface Attestation {
  id: string;
  userId: string;
  userName?: string;
  subject?: string;
  fileName: string;
  contentType: string;
  size: number;
  validUntil?: string;
  uploadedAt: string;
  status: 'valid' | 'expired' | 'undated';
}

export interface DataUsageEdge {
  from: string;
  to: string;
  relation: string;
  projectId: string;
}

export interface DataUsageReport {
  generatedAt: string;
  summary: {
    datasets: number;
    hdsDatasets: number;
    projects: number;
    users: number;
    organizations: number;
    workloads: number;
    edges: number;
  };
  nodes: DataUsageNode[];
  edges: DataUsageEdge[];
}

export interface RbacSubject {
  type: string;
  id: string;
  name: string;
}

export interface RbacResource {
  type: string;
  id: string;
  name: string;
  ownerType: string;
  ownerId: string;
  ownerName: string;
  classification: string;
}

export interface RbacCell {
  subjectType: string;
  subjectId: string;
  subjectName: string;
  resourceType: string;
  resourceId: string;
  resourceName: string;
  role: string;
  source: string;
  inherited: boolean;
}

export interface RbacMatrixReport {
  generatedAt: string;
  summary: {
    users: number;
    organizations: number;
    projects: number;
    datasets: number;
    ontologies: number;
    datasources: number;
    grants: number;
    inherited: number;
  };
  subjects: RbacSubject[];
  resources: RbacResource[];
  cells: RbacCell[];
}

export interface VersionInfo {
  version: string;
  backendVersion: string;
  edition: string;
  defaultTheme: string;
  /** `"blocked"` when this installation withdraws downloads to a local
   *  machine. Carried here because the dataset screens need it and this is
   *  the one cheap call the shell already makes. */
  datasetDownload: 'allowed' | 'blocked';
}

export interface UserPreferences {
  organizations: Organization[];
}




export interface SearchResult {
  kind: string;
  id: string;
  label: string;
  sublabel?: string;
  projectId?: string;
}

export interface EffectiveSetting {
  key: string;
  envVar: string;
  kind: 'duration' | 'string' | 'url' | 'enum';
  label: string;
  description: string;
  values?: string[];
  fallback: string;
  secret: boolean;
  /** A fact rather than a setting: determined by the build or the deployment,
   *  shown for visibility and refused for writing. */
  readOnly: boolean;
  value: string;
  /** Where the current value comes from, so an operator can tell why it is
   *  what it is rather than guessing between manifest and environment. */
  source: 'stored' | 'environment' | 'default' | 'build';
  overridable: boolean;
}

export type HealthSeverity = 'critical' | 'warning' | 'info';

export interface HealthAlert {
  severity: HealthSeverity;
  /**
   * Whose problem this is. A failed job belongs to whoever ran it and has
   * context on their own screen; a platform condition belongs to whoever keeps
   * the installation alive. Only platform conditions are alerted on and kept
   * in the history.
   */
  scope: 'platform' | 'user';
  source: string;
  summary: string;
  detail?: string;
  since?: string;
  /** Administration section an operator should open to act on this. */
  action?: string;
}

export interface HealthReport {
  generatedAt: string;
  status: 'healthy' | 'degraded' | 'critical';
  alerts: HealthAlert[];
}

/** One condition, from the moment it was observed to the moment it cleared. */
export interface HealthEvent {
  id: string;
  key: string;
  source: string;
  severity: HealthSeverity;
  summary: string;
  detail?: string;
  raisedAt: string;
  /** Absent while the condition is still current. */
  resolvedAt?: string;
}

export interface HealthHistory {
  items: HealthEvent[];
  since?: string;
  /**
   * False when no store is configured. Distinguished from an empty history on
   * purpose: "nothing recorded" and "nothing happened" are different answers,
   * and conflating them makes a silent platform read as a healthy one.
   */
  recording: boolean;
}

/** A credential a user presents instead of a browser session. */
/** A principal that is not a person: it belongs to an organization, can hold
 *  roles and own resources, and cannot sign in. Its credentials are tokens. */
export interface ServiceAccount {
  username: string;
  purpose?: string;
  /** The person who answers for what this account does. Required at creation. */
  responsible?: string;
  organizations?: string[];
  enabled: boolean;
  /** How many of its credentials are live. None means it does nothing; five is
   *  a question. */
  tokens: number;
}

export interface ApiToken {
  id: string;
  userId: string;
  /** Named by its owner, so revoking the right one does not require guessing. */
  name: string;
  createdAt: string;
  expiresAt?: string;
  revokedAt?: string;
  lastUsedAt?: string;
  /** What the token may do, below what its owner may do. Absent or ["full"]
   *  means unrestricted, which is what tokens were before scopes existed. */
  scopes?: string[];
  /** Set when the credential belongs to a component rather than to a person:
   *  a backup runner, a validator, a pipeline. It is what tells a service
   *  account apart from somebody's personal token in the same table. */
  component?: string;
}

/** A project role held by every member of an organization. */
export interface ProjectOrganizationRole {
  organizationId: string;
  organizationName?: string;
  role: 'viewer' | 'editor' | 'admin';
}

/** What the platform returns after creating an account or resetting a password. */
export interface CreatedUser {
  userId: string;
  username?: string;
  /** Shown once and not recoverable; the user must change it at first sign-in. */
  temporaryPassword: string;
  note?: string;
}

/** One piece of software the platform ships. */
export interface InventoryItem {
  name: string;
  version: string;
  licence: string;
  /** platform, backend, frontend, infrastructure, or build tooling. */
  component: string;
  /** Where the licence came from: read from the dependency, stated by us, or unresolved. */
  origin: 'detected' | 'declared' | 'unresolved';
  role?: string;
  upstream?: string;
}

export interface SoftwareInventory {
  generatedAt: string;
  note: string;
  counts: { total: number; unknown: number };
  items: InventoryItem[];
}

export interface ModuleInfo {
  id: string;
  name: string;
  enabled: boolean;
  version?: string;
}


/** What `GET /builds/{id}/dockerfile` answers: the file, and where it was read
 *  from. A system environment reads it from the repository the platform was
 *  built from, so `sourceUrl` points at that file rather than at a build. */
export interface DockerfileResponse {
  buildId: string;
  projectId?: string;
  gitRepository?: string;
  gitRef?: string;
  dockerfilePath?: string;
  sourceUrl?: string;
  content: string;
}

/** A project's environment variable: what the work needs, as opposed to what a
 *  person carries. `value` is absent for a member who may not read it. */
export interface ProjectVariable {
  name: string;
  value?: string;
  description?: string;
  updatedBy?: string;
  updatedAt: string;
}

/** One row of an ontology filter: the object, what it is, and what it holds.
 *  The API answers with these; it does not answer with columns and rows. */
export interface OntologyQueryItem {
  object: string;
  type: string;
  parent: string;
  attributes?: string[];
  references?: string[];
  links?: string[];
  count: number;
  bytes: number;
}

/** Whether an ontology still describes its source. An ontology is a
 *  photograph presented as a fact: the June scan of a study said "18,738
 *  objects" with the same confidence as September's 24,179, and nothing on
 *  screen said the study had gained eleven subjects in between. */
export interface OntologyFreshness {
  generatedAt: string;
  ageDays: number;
  manifestObjects: number;
  sourceObjects: number;
  drift: number;
  stale: boolean;
  checkedAt: string;
}

/** Who the study covers, and who an extract assembled by modality would leave
 *  out. Computed from the stored manifest, so it answers for ontologies
 *  scanned months ago too. */
export interface OntologyModalityCoverage {
  name: string;
  subjects: number;
  objects: number;
  missingSubjects: string[];
  /** Les dossiers que cette modalite range sous elle. Vide quand elle n'en
   *  range aucun - OPTOS pose ses images directement sous la modalite, et un
   *  filtre par dossier n'a donc rien a lui dire. */
  dataTypes?: string[];
}

/** Ce que chaque genre de fichier pese dans l'etude.
 *
 *  L'axe qui permet a une divulgation d'etre plus petite que le dossier ou
 *  elle vit : sur l'ANTERION de PREMYOM1000 les mesures sont 349 CSV pour
 *  37 Mo et les images 20 115 fichiers pour 41 Go. */
export interface OntologyFormatCoverage {
  name: string;
  objects: number;
  totalBytes: number;
}

export interface OntologyCompleteness {
  subjects: number;
  modalities: OntologyModalityCoverage[];
  /** Vide sur une photographie prise avant qu'on compte les genres : « pas
   *  mesure », et non « cette etude ne contient aucun fichier ». */
  formats?: OntologyFormatCoverage[];
  /** Les tables de mesure, totalisees pareil. Sept sur l'ANTERION de
   *  PREMYOM1000, chacune chez les trente sujets - c'est a ca que ressemble
   *  un axe, et c'est ce qu'une liste de noms de fichiers cachait. */
  tables?: OntologyFormatCoverage[];
  /** Les dossiers qu'une modalite range sous elle - CorneaMaps,
   *  SegmentOverlays, DICOM. L'axe que le genre ne sait pas dire : les
   *  surimpressions de segmentation et les images du visualiseur enfermees
   *  dans l'export DICOM sont toutes des PNG. */
  dataTypes?: OntologyFormatCoverage[];
  completeSubjects: number;
}

/** Les projets qui montent un objet du catalogue, et le nombre de ceux que
 *  l'appelant n'a pas a connaitre. */
export interface MountedProjectList {
  items: { id: string; name: string }[];
  hidden: number;
}

/** A named selection of files, frozen when it is declared. It duplicates
 *  nothing: the paths point into the dataset where the data already lives, and
 *  a mount builds a tree of links over them. */
/** Comment les chemins d'un dataset sont lus : quel niveau porte le sujet, la
 *  visite, la modalite. Positionnel et pas une expression reguliere - une
 *  regle qu'on peut se tromper subtilement, sur des donnees de sante, rangees
 *  sous le mauvais patient et decouvertes des mois plus tard, c'est un danger
 *  avec un champ texte. */
export interface DatasetPathLayout {
  declared: boolean;
  subjectLevel?: number;
  visitLevel?: number;
  modalityLevel?: number;
  /** Le niveau sous la modalite : le genre de donnee que l'appareil a produit.
   *  Le seul dont l'absence sur un chemin est normale - une modalite qui pose
   *  ses fichiers en vrac n'en a pas, et se lit quand meme. */
  dataTypeLevel?: number;
  description: string;
  /** Les mots du metier qui possede la donnee. Vides, la plateforme reste
   *  generique - entite, periode, categorie - plutot que de parler clinique a
   *  une banque. */
  subjectName?: string;
  visitName?: string;
  modalityName?: string;
  dataTypeName?: string;
}

/** Ce qu'une ontologie dit du sens des donnees, et ce que la plateforme a
 *  mesure a cote (ADR-047).
 *
 *  Un seul champ libre : un formulaire de quatorze champs etiquetes est un
 *  formulaire que personne ne remplit, et la moitie de ces etiquettes etait le
 *  vocabulaire d'un hopital sur une plateforme vendue aussi a des banques.
 *  Un paragraphe est neutre par construction. */
export interface OntologyCardContent {
  version: number;
  text?: string;
  declaredBy?: string;
  declaredAt?: string;
}

/** Les chiffres que la plateforme a pris elle-meme. Ils voyagent avec la
 *  declaration : une card qui ne repete que ce qu'on lui a dit est une
 *  brochure. Sans verdict - une prose ne se verifie pas. */
export interface OntologyMeasured {
  subjects?: number;
  /** Ce que la lecture a produit, donc ce qu'un extrait peut prendre. */
  objects?: number;
  /** Les cles que la regle ne couvre pas. Montrees a part, jamais fondues
   *  dans le total : la card affichait 3 994 en haut et avouait en bas une
   *  forme qui n'avait rien produit, pour 3 993 objets reellement stockes. */
  unreadable?: number;
  modalities?: string[];
  firstVisit?: string;
  lastVisit?: string;
  method?: string;
  at?: string;
}

/** Si quelque chose a deja regarde *dans* les fichiers, et ce qu'il y a trouve.
 *  `ran: false` n'est pas « rien trouve » : c'est « personne n'a verifie ». */
export interface OntologyStructureSummary {
  ran: boolean;
  identifiersPresent?: boolean | null;
  checked?: string[];
  present?: string[];
  method?: string;
  at?: string;
}

/** La regle qui a produit une photographie, telle qu'elle etait ce jour-la. */
export interface OntologyReadingRule {
  source?: string;
  description?: string;
  subjectLevel?: number;
  visitLevel?: number;
  modalityLevel?: number;
  dataTypeLevel?: number;
  subjectName?: string;
  visitName?: string;
  modalityName?: string;
  dataTypeName?: string;
}

/** Ce qu'un rescan a change, et pourquoi : deux photographies different soit
 *  parce que la donnee a bouge, soit parce que la lecture a change, et les
 *  deux appellent des reactions opposees. */
export interface OntologyScanDifference {
  readingChanged: boolean;
  previousReading?: string;
  currentReading?: string;
  previousObjects: number;
  currentObjects: number;
  previousSubjects: number;
  currentSubjects: number;
}

/** Une photographie de la source, conservee apres que la suivante l'a
 *  remplacee. Un rescan remplace le manifeste (ADR-043), donc sans historique
 *  la lecture contre laquelle un extrait a ete decoupe disparait au scan
 *  suivant. */
export interface OntologyScan {
  id: string;
  generatedAt: string;
  generatedBy?: string;
  study?: string;
  subjects: number;
  visits: number;
  modalities: number;
  objects: number;
  unreadable: number;
  totalBytes: number;
  reading: OntologyReadingRule;
  difference?: OntologyScanDifference;
}

export interface OntologyCard {
  declared: boolean;
  card?: OntologyCardContent | null;
  measured?: OntologyMeasured;
  structure?: OntologyStructureSummary;
}

export interface DatasetPathLayoutTrial {
  items: { path: string; subject: string; visit: string; modality: string; dataType?: string }[];
  recognised: number;
  sampled: number;
  description: string;
}

/** Les fichiers qu'un extrait a geles. `shown` est la page, `total` l'extrait :
 *  confondre les deux ferait prendre 500 fichiers affiches pour la taille de
 *  l'etude. */
export interface ExtractMembers {
  extract: Extract;
  members: { path: string; subjectId: string; visit: string; modality: string; sizeBytes: number }[];
  subjects: string[];
  shown: number;
  total: number;
}

/** Les fichiers geles sont-ils encore dans le bucket ? Mesure sur un
 *  echantillon, et les champs le disent. */
export interface ExtractIntegrity {
  checked: number;
  missing: number;
  missingPaths?: { path: string }[];
  total: number;
  complete: boolean;
}

/** Ce qu'une suppression emporte, demande avant de la confirmer. */
export interface DeletionCost {
  ontologies?: number;
  extracts?: number;
  objects?: number;
}

export type ExtractLevel = 'subject' | 'visit' | 'modality';

/** Une lecture accordee sur un extrait.
 *
 *  Preter une selection sans preter l'etude dont elle sort, et sans s'en
 *  dessaisir : un extrait est gele, donc le seul role est la lecture. */
export interface ExtractAccess {
  extractId: string;
  subjectType: string;
  subjectId: string;
  subjectName?: string;
  role: string;
  createdAt: string;
  updatedAt: string;
}

/** Une ligne de la matrice de creation (ADR-049) : ce qu'un role peut
 *  faire naitre. Les trois lignes fournies sont verrouillees ; les autres
 *  sont a l'installation. */
export interface PlatformRole {
  key: string;
  name: string;
  description: string;
  capabilities: string[];
  locked: boolean;
  /** This installation ticked or unticked a box on a shipped row, so it no
   *  longer reads as the platform's default. */
  changed?: boolean;
  assignable: boolean;
  heldBy?: number;
  createdAt?: string;
  updatedAt?: string;
}

export interface PlatformRoleAssignment {
  userId: string;
  roleKey: string;
  assignedBy?: string;
  assignedAt: string;
}

export interface MyCapabilities {
  role: { key: string; name: string };
  capabilities: Record<string, boolean>;
}

export interface OrganizationPolicy {
  organizationId: string;
  /** What belonging gives on what the organization owns: nothing, reading,
   *  or reading and writing. Written as a grant to the organization when an
   *  object is created for it or transferred to it; never retroactive. */
  membershipGrant: 'none' | 'reader' | 'writer';
  updatedAt?: string;
  updatedBy?: string;
}

export interface OrganizationAdmin {
  organizationId: string;
  subjectType: string;
  subjectId: string;
  subjectName?: string;
  createdAt: string;
}

export interface DatasourceAccess {
  datasourceId: string;
  subjectType: string;
  subjectId: string;
  subjectName?: string;
  role: string;
  createdAt: string;
  updatedAt: string;
}

export interface Extract {
  ownerType?: string;
  ownerId?: string;
  ownerName?: string;
  id: string;
  ontologyId: string;
  projectId: string;
  ownerUserId: string;
  name: string;
  description: string;
  subjects: string[];
  modalities: string[];
  visits: string[];
  /** L'ordre des niveaux que le montage construit, et la seconde moitie de ce
   *  qu'est un extrait : la selection dit quels fichiers, la disposition dit
   *  comment ils sont ranges pour travailler. Absent = sujet d'abord. */
  layout?: ExtractLevel[];
  objectCount: number;
  totalBytes: number;
  createdAt: string;
  updatedAt: string;
}

/** What a scan reports back about what it just read. */
export interface OntologyManifestSummary {
  study?: string;
  summary?: {
    subjects?: number;
    visits?: number;
    modalities?: number;
    objects?: number;
    unrecognised?: number;
  };
}

/** How big a dataset is. Nothing stores it - an object store knows its size
 *  only by being listed - so it is measured on demand and cached. */
export interface DatasetUsage {
  objects: number;
  totalBytes: number;
  truncated: boolean;
  measuredAt: string;
}

/** What every log endpoint answers with. The payload carries the identifiers
 *  alongside the text, so a caller that wants the text has to reach for it. */
export interface LogsResponse {
  logs?: string;
  pending?: boolean;
  persisted?: boolean;
  /** Set when the pod is gone and its output cannot be recovered. */
  unavailable?: string;
}

/** Un jeton qui appartient au projet et non à une personne : il survit au
 *  départ de celui qui l'a créé, et ne sait qu'appeler les applications de son
 *  projet. */
export interface ProjectToken {
  id: string;
  userId: string;
  projectId: string;
  name: string;
  scopes?: string[];
  createdAt: string;
  expiresAt?: string | null;
  revokedAt?: string | null;
  lastUsedAt?: string | null;
}

/** Où en est le démarrage d'un workspace, et où il s'est arrêté. Cinq étapes
 *  plutôt qu'une traduction de Kubernetes : personne ne devrait avoir à lire
 *  des événements de pod pour savoir que c'est le stockage qui coince. */
export interface WorkspaceStartupStep {
  key: 'requested' | 'scheduled' | 'image' | 'storage' | 'environment';
  state: 'done' | 'running' | 'failed' | 'waiting';
  detail?: string;
  technical?: string;
}

export interface WorkspaceStartup {
  steps: WorkspaceStartupStep[];
  /** Le démarrage ne progressera pas tout seul : inutile d'attendre. */
  stuck: boolean;
}

/** L'état des services d'IA : l'assistant, l'assistant de code et les agents
 *  répondent tous par la même passerelle de modèles, donc ils partagent un état. */
/** Une instruction permanente laissee a la plateforme, ecrite par son auteur
 *  dans ses propres mots. La mission n'est jamais interpretee par la
 *  plateforme : elle part telle quelle au modele. */
/** Un groupe d'agents sur un meme sujet, avec le but ecrit par son
 *  proprietaire. Rien n'interprete ce but : c'est du texte, comme une mission. */
export interface AgentTeam {
  id: string;
  ownerUserId: string;
  projectId?: string;
  name: string;
  purpose: string;
  createdAt: string;
  updatedAt: string;
}

/** Une ligne de l'organisation : qui peut demander quoi a qui.
 *
 *  Ecrite d'avance par une personne, jamais decidee par un modele pendant
 *  qu'il travaille. On lit l'organisation pour savoir ce qui est permis,
 *  au lieu de depouiller des journaux d'execution. */
export interface AgentMandate {
  id: string;
  teamId: string;
  leadId: string;
  memberId: string;
  action: string;
  grantedByUserId: string;
  createdAt: string;
}

/** Ce que les agents d'une installation ont le droit de faire, et ce qu'ils ont
 *  fait. Lu par quelqu'un qui ne les a pas construits - sa direction des
 *  risques, son juridique, son qualite - donc tout y est nomme. */
export interface AgentGovernanceReport {
  generatedAt: string;
  windowDays: number;
  agents: AgentGovernanceRow[];
  mandates: AgentGovernanceMandate[];
  summary: {
    agents: number;
    /** Combien peuvent changer quelque chose. Ce n'est pas le meme chiffre que
     *  le nombre d'agents, et c'est celui qu'on demande en premier. */
    canAct: number;
    teams: number;
    mandates: number;
    runs: number;
    actions: number;
  };
}

export interface AgentGovernanceRow {
  agentId: string;
  name: string;
  owner: string;
  projectId: string;
  project: string;
  team?: string;
  role: Agent['role'];
  schedule: Agent['schedule'];
  enabled: boolean;
  mayDo: string[];
  runs: number;
  /** Compte les actions relevees par la plateforme, jamais celles que le
   *  rapport d'un agent affirme avoir faites. */
  acted: number;
  lastRunAt?: string;
}

export interface AgentGovernanceMandate {
  teamId: string;
  team: string;
  lead: string;
  member: string;
  action: string;
  grantedBy: string;
  since: string;
}

export interface Agent {
  id: string;
  ownerUserId: string;
  projectId?: string;
  /** L'equipe dans laquelle il travaille. Vide veut dire seul, ce que
   *  faisaient tous les agents avant qu'il y ait des equipes. */
  teamId?: string;
  /** Ce qu'il est dans cette equipe, et le plafond de ce qu'il peut detenir.
   *  Un observateur ne garde aucune action, meme si on lui en accorde une. */
  role: 'observer' | 'operator' | 'lead';
  name: string;
  mission: string;
  schedule: 'manual' | 'hourly' | 'daily';
  /** Ce que l'agent a le droit de changer. Vide veut dire qu'il regarde et
   *  rapporte, ce qui est le defaut. */
  actions: string[];
  enabled: boolean;
  createdAt: string;
  updatedAt: string;
  lastRunAt?: string;
  lastReport?: string;
  /** Le dernier passage n'a rien trouve a signaler. Distingue d'un agent
   *  casse, qui ressemble exactement au meme silence. */
  lastQuiet: boolean;
}

export interface AgentRun {
  id: string;
  agentId: string;
  /** Ce qu'une personne a demandé, quand ce passage vient d'une question et
   *  non de l'horaire. Même fil que les passages programmés : le carnet est
   *  le récit de ce que l'agent a fait, et la première question qu'on pose
   *  sur une action est ce qui l'a déclenchée. */
  question?: string;
  report: string;
  quiet: boolean;
  /** Ce qui a reellement eu lieu, releve des appels qui ont abouti et non lu
   *  dans le rapport, qui est la seule partie qui peut se tromper avec aplomb. */
  actions: string[];
  error?: string;
  startedAt: string;
  finishedAt?: string;
}

export interface AgentInput {
  name: string;
  mission: string;
  schedule: Agent['schedule'];
  projectId?: string;
  actions: string[];
  enabled?: boolean;
  teamId?: string;
  role?: Agent['role'];
}

/** Un pas d'un workflow (ADR-046). La sequence est l'ordre ; l'index est
 *  derive de la position, jamais saisi. */
export interface WorkflowStep {
  index: number;
  /** Un pas de raisonnement confie au modele, ou une attente durable d'une
   *  personne nommee. Liste fermee. */
  kind: 'agent' | 'approval';
  name: string;
  /** La consigne d'un pas agent, dans les mots de l'auteur. Jamais interpretee. */
  instruction?: string;
  actions?: string[];
  /** Qui un pas d'approbation attend. */
  approverUserId?: string;
}

/** Ce qui s'execute quand un agent travaille : un projet, des horaires, une
 *  sequence de pas. Un agent d'aujourd'hui est un workflow d'un seul pas. */
export interface Workflow {
  id: string;
  ownerUserId: string;
  projectId: string;
  name: string;
  schedule: 'manual' | 'hourly' | 'daily';
  steps: WorkflowStep[];
  enabled: boolean;
  createdAt: string;
  updatedAt: string;
  lastRunAt?: string;
}

export type WorkflowRunStatus =
  | 'pending'
  | 'running'
  | 'waiting_approval'
  | 'succeeded'
  | 'failed'
  | 'cancelled';

/** Ce qui s'est passe a un pas d'un run. Les actions sont ce que la
 *  plateforme a vu, jamais ce que le modele a dit. */
export interface WorkflowStepRun {
  index: number;
  status: WorkflowRunStatus;
  attempts: number;
  output?: string;
  actions: string[];
  error?: string;
  approvedByUserId?: string;
  startedAt?: string;
  finishedAt?: string;
}

/** Un run, persiste apres chaque pas : il se relit sans aucune memoire du
 *  processus qui l'a lance. */
export interface WorkflowRun {
  id: string;
  workflowId: string;
  status: WorkflowRunStatus;
  steps: WorkflowStepRun[];
  error?: string;
  startedAt: string;
  updatedAt: string;
  finishedAt?: string;
}

export interface WorkflowInput {
  projectId?: string;
  name: string;
  schedule: Workflow['schedule'];
  steps: Array<Omit<WorkflowStep, 'index'>>;
}

export interface AIServicesStatus {
  /** Faux là où aucune passerelle n'est déployée : l'interface masque alors la
   *  brique au lieu d'afficher une panne pour ce qui n'a jamais été installé. */
  configured: boolean;
  /** Vrai la ou la plateforme a de quoi faire tourner un agent : une memoire et
   *  un moteur. L'edition dit ce qui est vendu, pas ce qui est installe. */
  agents: boolean;
  mode?: 'full' | 'degraded' | 'down';
  capabilities?: Record<string, boolean>;
  detail?: string;
  checkedAt?: string;
}

/** Un role tel qu'il peut etre donne a quelqu'un ici. */
export interface AssignableRole {
  key: string;
  name: string;
  description?: string;
  /** Ce que la plateforme accorde d'elle-meme. Affiche sur un role maison
   *  parce que c'est ce que la personne obtient reellement tant que la matrice
   *  n'a rien de plus a dire. */
  basedOn: string;
  builtin: boolean;
}

/** Une ligne de la matrice : un role, et ce qu'il peut faire colonne par
 *  colonne. Les lignes verrouillees decrivent la plateforme elle-meme et ne
 *  s'editent pas - c'est la ou une installation dit ce qu'elle veut. */
export interface RbacPolicyRow {
  role: string;
  key: string;
  locked?: boolean;
  basedOn?: string;
  description?: string;
  project: string;
  dataset: string;
  ontology: string;
  datasource: string;
  environment: string;
  workload: string;
  governance: string;
}

export interface RbacPolicyResponse {
  rows: RbacPolicyRow[];
  /** Combien de sujets portent chaque role. Un role porte ne peut pas etre
   *  supprime, et le nombre dit pourquoi. */
  assignmentCounts: Record<string, number>;
  updatedAt: string;
}

/** Ce qu'un noeud peut encore accepter comme volume. */
export interface StorageCapacityNode {
  name: string;
  /** Ce que les volumes existants ont deja reserve. */
  claimed: number;
  /** Ce qu'un nouveau volume peut encore reserver ici. */
  schedulable: number;
  allocatable: number;
  /** Le disque reellement inutilise - une autre question, et un nombre en
   *  general bien plus grand. Les deux sont montres cote a cote parce que leur
   *  ecart est tout le piege. */
  freeDisk: number;
  headroomRatio: number;
}

export interface StorageCapacityReport {
  /** Faux quand la couche de stockage n'a pas pu etre interrogee. Les chiffres
   *  sont alors absents plutot que nuls : une jauge dessinee a partir de zeros
   *  se lit comme un cluster vide, soit l'inverse de ce qui est rapporte. */
  available: boolean;
  source?: string;
  detail?: string;
  nodes?: StorageCapacityNode[];
  totalClaimed: number;
  totalSchedulable: number;
  totalAllocatable: number;
  totalFreeDisk: number;
  /** Le seuil sur lequel la plateforme alerte, pour que l'ecran et l'alerte ne
   *  puissent pas diverger sur le moment de s'inquieter. */
  warnBelow: number;
}

/** Ce que la plateforme a servi, sur une periode : des personnes et des
 *  actions, par opposition a UsageTotal qui compte des vCPU-heures. */
export interface ActivityReport {
  since: string;
  until: string;
  /** Ce que l'audit detient reellement, souvent different de la periode
   *  demandee. Un rapport sur 90 jours dont les enregistrements commencent il
   *  y a 12 jours n'est pas un trimestre calme, et l'ecran doit pouvoir le
   *  dire. Absent quand l'audit est vide. */
  coversSince?: string;
  coversUntil?: string;
  totalEvents: number;
  people: { actor: string; organization?: string; events: number; lastSeen?: string }[];
  /** La coupe dans laquelle un pilote se raconte : une installation partagée
   *  entre un industriel, une école et un institut se fait demander combien
   *  chacun s'en est servi, pas combien chaque compte a fait. */
  organizations: { organization: string; people: number; events: number }[];
  actions: { action: string; count: number }[];
  /** Compte des *personnes* par jour, pas des evenements : un import massif
   *  ecrit des centaines de milliers de lignes et enterrerait une semaine de
   *  travail reel sous une seule operation machine. */
  daily: { day: string; people: number; events: number }[];
  actionsShown: number;
  actionsTotal: number;
}

/* -- flows ----------------------------------------------------------------- */

/** One node of a graph: a job specification plus what it waits for. */
export interface FlowStep {
  /** Identifies the step inside its flow and is what dependsOn names. Stable
   *  across runs, which is what lets a resume say "this one already
   *  succeeded". */
  key: string;
  name?: string;
  image: string;
  command?: string[];
  args?: string[];
  hardwareTier?: string;
  dependsOn?: string[];
}

export interface Flow {
  id: string;
  projectId: string;
  name: string;
  description?: string;
  ownerUserId?: string;
  steps: FlowStep[];
  /** How many steps may run at once. A graph that fans out to fifty steps
   *  must not ask the cluster for fifty pods because its author drew fifty
   *  boxes. */
  maxParallel: number;
  createdAt: string;
  updatedAt: string;
}

export type FlowRunStatus = 'running' | 'succeeded' | 'failed' | 'cancelled';
export type FlowStepStatus =
  | 'pending'
  | 'running'
  | 'succeeded'
  | 'failed'
  | 'skipped'
  | 'reused';

export interface FlowRun {
  id: string;
  flowId: string;
  projectId: string;
  status: FlowRunStatus | string;
  startedBy: string;
  startedAt: string;
  finishedAt?: string | null;
  /** The run this one continues, absent on a first run. */
  resumeOf?: string;
}

export interface FlowStepRun {
  runId: string;
  stepKey: string;
  status: FlowStepStatus | string;
  /** The job this step launched, or the job a reused step was satisfied by. */
  jobId?: string;
  startedAt?: string | null;
  finishedAt?: string | null;
  /** Why the step is in its state when the state alone does not say: which
   *  upstream failure skipped it, which run it was reused from. */
  reason?: string;
}

/* -- dataset snapshots ----------------------------------------------------- */

/** One reading of a dataset: what it held at an instant, not a copy of it. */
export interface DatasetSnapshot {
  id: string;
  datasetId: string;
  /** What a person calls it: "before the November re-export". */
  label?: string;
  takenBy: string;
  takenAt: string;
  objects: number;
  totalSize: number;
  /** The dataset this snapshot's bytes were copied into, absent when nothing
   *  was copied - which is the normal case. */
  copyDatasetId?: string;
}

export interface SnapshotEntry {
  path: string;
  size: number;
  etag: string;
  lastModified: string;
}

export interface SnapshotChange {
  path: string;
  kind: 'added' | 'removed' | 'modified';
  was?: SnapshotEntry;
  now?: SnapshotEntry;
}

export interface SnapshotComparison {
  changes: SnapshotChange[];
  total: number;
  /** Said explicitly, because an empty list reads two ways and only one of
   *  them is true here. */
  identical: boolean;
}

/* -- budgets --------------------------------------------------------------- */

/** One project's monthly allowance and what it has used of it.
 *
 *  The unit is vCPU-hours, not money: this platform runs on hardware somebody
 *  already owns, so a price per hour would be a number the product invented. */
export interface BudgetState {
  projectId: string;
  projectName?: string;
  /** The allowance. Zero means no budget, which is the default - a budget
   *  nobody set must never refuse anything. */
  vcpuHours: number;
  consumed: number;
  /** Reported even with no budget set: consumption is worth seeing before
   *  anybody decides what the limit should be. */
  percent: number;
  /** First day of the month this covers. */
  period: string;
}
