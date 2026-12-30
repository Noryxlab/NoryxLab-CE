package handlers

import (
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/dataset"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/objectstore"
	"strings"
	"time"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/auth"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/edition"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/iam/keycloak"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/notify"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/runtime"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/settings"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/store"
	"github.com/minio/minio-go/v7"
)

type Handlers struct {
	projectStore    store.ProjectStore
	appStore        store.AppStore
	buildStore      store.BuildStore
	jobStore        store.JobStore
	podStore        store.PodStore
	workspaceStore  store.WorkspaceStore
	sessionStore    store.SessionStore
	auditStore      store.AuditStore
	egressRuleStore store.EgressRuleStore
	accessStore     store.AccessStore
	// teamStore is optional: an installation without it behaves exactly
	// as the platform did before teams existed, which is what makes this
	// safe to deploy before the interface that drives it.
	teamStore store.TeamStore
	// organizationStore names who administers what an organization owns.
	// Optional like teamStore: without it nobody administers by organization,
	// which is the safe direction.
	organizationStore store.OrganizationStore
	// platformRoleStore holds what a role may create (ADR-049). Optional:
	// without it everybody is a user and the administrator is the realm role.
	platformRoleStore      store.PlatformRoleStore
	secretStore            store.SecretStore
	projectVariableStore   store.ProjectVariableStore
	datasetStore           store.DatasetStore
	datasourceStore        store.DatasourceStore
	ontologyStore          store.OntologyStore
	extractStore           store.ExtractStore
	repositoryStore        store.RepositoryStore
	projectResourceStore   store.ProjectResourceStore
	projectOntologyStore   store.ProjectOntologyStore
	userPreferenceStore    store.UserPreferenceStore
	rbacPolicyStore        store.RBACPolicyStore
	roleBaseCache          *rbacRoleBaseCache
	backupRunStore         store.BackupRunStore
	agentStore             store.AgentStore
	assistantConversations store.AssistantConversationStore
	workflowStore          store.WorkflowStore
	// api is the platform's own HTTP surface, attached once the router exists,
	// for the one caller inside the process that uses the API as a client: an
	// agent acting as its owner. A pointer, because Handlers travels by value
	// and the router is built after it.
	api                  *apiSurface
	agentTeamStore       store.AgentTeamStore
	notifier             *notify.Notifier
	workspaceMaxLifetime time.Duration
	passwordLinkLifetime time.Duration
	datasetSizeStore     store.DatasetSizeStore
	settings             *settings.Resolver
	storageEndpointStore store.StorageEndpointStore
	classificationStore  store.ClassificationStore
	classificationCache  *classificationCache
	runtime              runtime.Runner
	authVerifier         auth.Verifier
	keycloak             *keycloak.Client
	minioClient          *minio.Client
	// datasetStores resolves a dataset's object store. Nil in production,
	// where datasetObjectStore builds one from the dataset's own credentials;
	// a test sets it to an in-memory store, which is the only way the code
	// that reads buckets gets exercised at all.
	datasetStores                    func(dataset.Dataset) (objectstore.Store, error)
	minioEndpoint                    string
	minioAccessKey                   string
	minioSecretKey                   string
	minioUseSSL                      bool
	minioRegion                      string
	secretsMasterKey                 string
	registryPullSecret               string
	registryPushSecret               string
	bootstrapAdminUser               string
	bootstrapAdminEmail              string
	organizationRequired             bool
	productName                      string
	healthEventStore                 store.HealthEventStore
	apiTokenStore                    store.APITokenStore
	oidcAudience                     string
	oidcFrontendClientID             string
	publicURL                        string
	authMode                         string
	serviceToken                     string
	workspaceJupyterImage            string
	workspaceVSCodeImage             string
	workspaceRStudioImage            string
	workspaceRuntimeImage            string
	workspaceNamespace               string
	workspaceCPU                     string
	workspaceCPURequest              string
	workspaceMemory                  string
	workspaceEphemeralStorageRequest string
	workspaceEphemeralStorageLimit   string
	workspacePVCEnabled              bool
	workspacePVCClass                string
	workspacePVCSize                 string
	extractCacheSize                 string
	extractCacheClass                string
	workspacePVCAccessMode           string
	workspacePVCMountPath            string
	workspaceProfilePVCEnabled       bool
	workspaceProfilePVCClass         string
	workspaceProfilePVCSize          string
	workspaceProfilePVCAccessMode    string
	workspaceProfilePVCMountPath     string
	projectFilesImage                string
	hardwareTierStore                store.HardwareTierStore
	quotaStore                       store.QuotaStore
	usageStore                       store.UsageStore
	budgetStore                      store.BudgetStore
	snapshotStore                    store.SnapshotStore
	attestationStore                 store.AttestationStore
	flowStore                        store.FlowStore
	backendVersion                   string
	edition                          string
	defaultTheme                     string
	editionHooks                     edition.Hooks
	buildRegistryProject             string
	harborURL                        string
	harborUsername                   string
	harborPassword                   string
	harborInsecureSkipVerify         bool
	harborCAFile                     string
	assistantURL                     string
	assistantInternalToken           string
	assistantDeveloperSigningKey     string
	assistantPublicURL               string
	llmaasBaseURL                    string
	llmaasAPIKey                     string
	assistantWorkspaceURL            string
}

type Options struct {
	// AssistantConversations keeps the threads of the project surface
	// (ADR-062). Nil on a build without it, and every use checks: a
	// conversation that cannot be stored must still be answered.
	AssistantConversations store.AssistantConversationStore

	// AgentStore holds the standing instructions users have left with the
	// platform. Passed here rather than as one more positional argument: the
	// constructor already takes more than anybody can read, and a store added
	// to that list is a store somebody wires in the wrong position.
	AgentStore store.AgentStore
	// AgentTeamStore holds the groups those agents work in. Separate from
	// AgentStore because a team outlives its members and is edited on its own.
	AgentTeamStore store.AgentTeamStore
	// OrganizationStore names who administers what an organization owns -
	// a right, granted, as opposed to belonging to it.
	OrganizationStore store.OrganizationStore
	// PlatformRoleStore holds the capability matrix's custom rows and who
	// holds which row.
	PlatformRoleStore store.PlatformRoleStore
	// WorkflowStore holds what runs when an agent works (ADR-046): ordered
	// steps and the durable runs that walk them.
	WorkflowStore        store.WorkflowStore
	RegistryPullSecret   string
	RegistryPushSecret   string
	BootstrapAdminUser   string
	BootstrapAdminEmail  string
	OrganizationRequired bool
	// ProductName is what this installation calls itself (ADR-015).
	ProductName string
	// HealthEventStore records what the platform noticed about itself.
	HealthEventStore store.HealthEventStore
	// APITokenStore holds the credentials users present instead of a session.
	APITokenStore store.APITokenStore
	// HardwareTierStore holds the machine sizes an administrator maintains.
	HardwareTierStore store.HardwareTierStore
	// QuotaStore holds what each project may run at once.
	QuotaStore store.QuotaStore
	// UsageStore holds what each project actually consumed.
	UsageStore       store.UsageStore
	BudgetStore      store.BudgetStore
	SnapshotStore    store.SnapshotStore
	AttestationStore store.AttestationStore
	FlowStore        store.FlowStore
	// OIDCAudience is the audience this platform requires in a token.
	OIDCAudience string
	// OIDCFrontendClientID is the client whose tokens must carry it.
	OIDCFrontendClientID string
	// PublicURL is the address users reach the platform at.
	PublicURL string
	// AuthMode gates the development header identity; see requireIdentity.
	AuthMode string
	// ServiceToken authenticates platform components that have no human
	// behind them, such as the scheduled backup trigger.
	ServiceToken                     string
	WorkspaceJupyterImage            string
	WorkspaceVSCodeImage             string
	WorkspaceRStudioImage            string
	WorkspaceRuntimeImage            string
	WorkspaceNamespace               string
	WorkspaceCPU                     string
	WorkspaceCPURequest              string
	WorkspaceMemory                  string
	WorkspaceEphemeralStorageRequest string
	WorkspaceEphemeralStorageLimit   string
	WorkspacePVCEnabled              bool
	WorkspacePVCClass                string
	WorkspacePVCSize                 string
	ExtractCacheSize                 string
	ExtractCacheClass                string
	WorkspacePVCAccessMode           string
	WorkspacePVCMountPath            string
	WorkspaceProfilePVCEnabled       bool
	WorkspaceProfilePVCClass         string
	WorkspaceProfilePVCSize          string
	WorkspaceProfilePVCAccessMode    string
	WorkspaceProfilePVCMountPath     string
	ProjectFilesImage                string
	BackendVersion                   string
	Edition                          string
	DefaultTheme                     string
	// AlertWebhookURL and AlertInstanceName configure operator alerting.
	// An empty URL disables it.
	AlertWebhookURL   string
	AlertInstanceName string
	// WorkspaceMaxLifetime is echoed here so the health report can tell which
	// workspaces the reaper should already have reclaimed.
	WorkspaceMaxLifetime time.Duration
	// PasswordLinkLifetime is how long an emailed password link stays valid.
	// The interface reads it back rather than naming a duration of its own:
	// copy that states a number the code no longer uses is how a screen starts
	// lying to the person reading it.
	PasswordLinkLifetime time.Duration
	// DatasetSizeStore holds what each dataset was measured at, out of band.
	DatasetSizeStore store.DatasetSizeStore
	// Settings resolves administrator overrides at use time, so a change takes
	// effect without a redeployment.
	Settings         *settings.Resolver
	SecretsMasterKey string
	MinIOClient      *minio.Client
	MinIOEndpoint    string
	MinIOAccessKey   string
	MinIOSecretKey   string
	MinIOUseSSL      bool
	MinIORegion      string
	EditionHooks     *edition.Hooks
	HarborURL        string
	// BuildRegistryProject is where derived build destinations are pushed.
	// Empty means a sibling of the platform's own registry project, which is
	// the sensible default and the one this installation should want: builds
	// beside the platform's images rather than among them.
	BuildRegistryProject         string
	HarborUsername               string
	HarborPassword               string
	HarborInsecureSkipVerify     bool
	HarborCAFile                 string
	AssistantURL                 string
	AssistantInternalToken       string
	AssistantDeveloperSigningKey string
	AssistantPublicURL           string
	LLMaaSBaseURL                string
	LLMaaSAPIKey                 string
	AssistantWorkspaceURL        string
}

// newNotifier resolves the webhook from the settings store when one exists, so
// an administrator can change the destination without a redeployment, and falls
// back to the boot configuration otherwise.
func newNotifier(options Options, keycloakClient *keycloak.Client) *notify.Notifier {
	if options.Settings == nil {
		return notify.New(options.AlertWebhookURL, options.AlertInstanceName)
	}
	notifier := notify.NewDynamic(func() (string, string) {
		return options.Settings.String(settings.KeyAlertWebhookURL),
			options.Settings.String(settings.KeyAlertInstanceName)
	}).WithFormat(func() string {
		return options.Settings.String(settings.KeyAlertFormat)
	})
	// The mail server is read from the realm rather than copied into the
	// platform's settings: Keycloak is what sends onboarding and password
	// resets, and a second copy here would be a second truth - the one that
	// matters being whichever nobody edited. Only the recipient is ours.
	if keycloakClient != nil {
		notifier = notifier.WithMail(func() notify.MailDestination {
			to := strings.TrimSpace(options.Settings.String(settings.KeyAlertEmail))
			if to == "" {
				return notify.MailDestination{}
			}
			smtpSettings, err := keycloakClient.SMTP()
			if err != nil || !smtpSettings.Configured() {
				return notify.MailDestination{}
			}
			// A relay demanding credentials cannot be used here: the realm
			// stores its password write-only, deliberately, so an
			// administrator cannot read somebody else's out of the screen.
			// Inside a cluster the bridge asks for none.
			if smtpSettings.Auth {
				return notify.MailDestination{}
			}
			return notify.MailDestination{
				Host: smtpSettings.Host, Port: smtpSettings.Port,
				From: smtpSettings.From, To: to, StartTLS: smtpSettings.StartTLS,
			}
		})
	}
	return notifier
}

func New(
	projectStore store.ProjectStore,
	appStore store.AppStore,
	buildStore store.BuildStore,
	jobStore store.JobStore,
	podStore store.PodStore,
	workspaceStore store.WorkspaceStore,
	sessionStore store.SessionStore,
	auditStore store.AuditStore,
	egressRuleStore store.EgressRuleStore,
	accessStore store.AccessStore,
	teamStore store.TeamStore,
	secretStore store.SecretStore,
	projectVariableStore store.ProjectVariableStore,
	datasetStore store.DatasetStore,
	datasourceStore store.DatasourceStore,
	ontologyStore store.OntologyStore,
	extractStore store.ExtractStore,
	repositoryStore store.RepositoryStore,
	projectResourceStore store.ProjectResourceStore,
	projectOntologyStore store.ProjectOntologyStore,
	userPreferenceStore store.UserPreferenceStore,
	rbacPolicyStore store.RBACPolicyStore,
	backupRunStore store.BackupRunStore,
	storageEndpointStore store.StorageEndpointStore,
	classificationStore store.ClassificationStore,
	runtime runtime.Runner,
	authVerifier auth.Verifier,
	keycloakClient *keycloak.Client,
	options Options,
) Handlers {
	hooks := edition.DefaultHooks()
	if options.EditionHooks != nil {
		if options.EditionHooks.RBAC != nil {
			hooks.RBAC = options.EditionHooks.RBAC
		}
		if options.EditionHooks.Feature != nil {
			hooks.Feature = options.EditionHooks.Feature
		}
		if options.EditionHooks.Audit != nil {
			hooks.Audit = options.EditionHooks.Audit
		}
	}

	return Handlers{
		api:                              &apiSurface{},
		projectStore:                     projectStore,
		appStore:                         appStore,
		buildStore:                       buildStore,
		jobStore:                         jobStore,
		podStore:                         podStore,
		workspaceStore:                   workspaceStore,
		sessionStore:                     sessionStore,
		auditStore:                       auditStore,
		egressRuleStore:                  egressRuleStore,
		accessStore:                      accessStore,
		teamStore:                        teamStore,
		secretStore:                      secretStore,
		projectVariableStore:             projectVariableStore,
		datasetStore:                     datasetStore,
		datasourceStore:                  datasourceStore,
		ontologyStore:                    ontologyStore,
		extractStore:                     extractStore,
		repositoryStore:                  repositoryStore,
		projectResourceStore:             projectResourceStore,
		projectOntologyStore:             projectOntologyStore,
		userPreferenceStore:              userPreferenceStore,
		rbacPolicyStore:                  rbacPolicyStore,
		roleBaseCache:                    &rbacRoleBaseCache{},
		backupRunStore:                   backupRunStore,
		notifier:                         newNotifier(options, keycloakClient),
		workspaceMaxLifetime:             options.WorkspaceMaxLifetime,
		passwordLinkLifetime:             options.PasswordLinkLifetime,
		datasetSizeStore:                 options.DatasetSizeStore,
		settings:                         options.Settings,
		agentStore:                       options.AgentStore,
		assistantConversations:           options.AssistantConversations,
		workflowStore:                    options.WorkflowStore,
		agentTeamStore:                   options.AgentTeamStore,
		organizationStore:                options.OrganizationStore,
		platformRoleStore:                options.PlatformRoleStore,
		storageEndpointStore:             storageEndpointStore,
		classificationStore:              classificationStore,
		classificationCache:              &classificationCache{},
		runtime:                          runtime,
		authVerifier:                     authVerifier,
		keycloak:                         keycloakClient,
		minioClient:                      options.MinIOClient,
		minioEndpoint:                    options.MinIOEndpoint,
		minioAccessKey:                   options.MinIOAccessKey,
		minioSecretKey:                   options.MinIOSecretKey,
		minioUseSSL:                      options.MinIOUseSSL,
		minioRegion:                      options.MinIORegion,
		secretsMasterKey:                 options.SecretsMasterKey,
		registryPullSecret:               options.RegistryPullSecret,
		registryPushSecret:               options.RegistryPushSecret,
		bootstrapAdminUser:               options.BootstrapAdminUser,
		bootstrapAdminEmail:              options.BootstrapAdminEmail,
		organizationRequired:             options.OrganizationRequired,
		productName:                      options.ProductName,
		healthEventStore:                 options.HealthEventStore,
		apiTokenStore:                    options.APITokenStore,
		oidcAudience:                     strings.TrimSpace(options.OIDCAudience),
		oidcFrontendClientID:             firstNonBlank(options.OIDCFrontendClientID, "noryx-frontend"),
		publicURL:                        strings.TrimSpace(options.PublicURL),
		authMode:                         options.AuthMode,
		serviceToken:                     options.ServiceToken,
		workspaceJupyterImage:            options.WorkspaceJupyterImage,
		workspaceVSCodeImage:             options.WorkspaceVSCodeImage,
		workspaceRStudioImage:            options.WorkspaceRStudioImage,
		workspaceRuntimeImage:            options.WorkspaceRuntimeImage,
		workspaceNamespace:               options.WorkspaceNamespace,
		workspaceCPU:                     options.WorkspaceCPU,
		workspaceCPURequest:              options.WorkspaceCPURequest,
		workspaceMemory:                  options.WorkspaceMemory,
		workspaceEphemeralStorageRequest: options.WorkspaceEphemeralStorageRequest,
		workspaceEphemeralStorageLimit:   options.WorkspaceEphemeralStorageLimit,
		workspacePVCEnabled:              options.WorkspacePVCEnabled,
		workspacePVCClass:                options.WorkspacePVCClass,
		workspacePVCSize:                 options.WorkspacePVCSize,
		extractCacheSize:                 options.ExtractCacheSize,
		extractCacheClass:                options.ExtractCacheClass,
		workspacePVCAccessMode:           options.WorkspacePVCAccessMode,
		workspacePVCMountPath:            options.WorkspacePVCMountPath,
		workspaceProfilePVCEnabled:       options.WorkspaceProfilePVCEnabled,
		workspaceProfilePVCClass:         options.WorkspaceProfilePVCClass,
		workspaceProfilePVCSize:          options.WorkspaceProfilePVCSize,
		workspaceProfilePVCAccessMode:    options.WorkspaceProfilePVCAccessMode,
		workspaceProfilePVCMountPath:     options.WorkspaceProfilePVCMountPath,
		projectFilesImage:                strings.TrimSpace(options.ProjectFilesImage),
		hardwareTierStore:                options.HardwareTierStore,
		quotaStore:                       options.QuotaStore,
		usageStore:                       options.UsageStore,
		budgetStore:                      options.BudgetStore,
		snapshotStore:                    options.SnapshotStore,
		attestationStore:                 options.AttestationStore,
		flowStore:                        options.FlowStore,
		backendVersion:                   options.BackendVersion,
		edition:                          strings.TrimSpace(options.Edition),
		defaultTheme:                     strings.TrimSpace(options.DefaultTheme),
		editionHooks:                     hooks,
		harborURL:                        strings.TrimSpace(options.HarborURL),
		buildRegistryProject:             strings.TrimSpace(options.BuildRegistryProject),
		harborUsername:                   strings.TrimSpace(options.HarborUsername),
		harborPassword:                   options.HarborPassword,
		harborInsecureSkipVerify:         options.HarborInsecureSkipVerify,
		harborCAFile:                     options.HarborCAFile,
		assistantURL:                     strings.TrimRight(strings.TrimSpace(options.AssistantURL), "/"),
		assistantInternalToken:           options.AssistantInternalToken,
		assistantDeveloperSigningKey:     strings.TrimSpace(options.AssistantDeveloperSigningKey),
		assistantPublicURL:               strings.TrimRight(strings.TrimSpace(options.AssistantPublicURL), "/"),
		llmaasBaseURL:                    strings.TrimRight(strings.TrimSpace(options.LLMaaSBaseURL), "/"),
		llmaasAPIKey:                     strings.TrimSpace(options.LLMaaSAPIKey),
		assistantWorkspaceURL:            strings.TrimRight(strings.TrimSpace(options.AssistantWorkspaceURL), "/"),
	}
}

// firstNonBlank returns the first value that is not empty after trimming.
func firstNonBlank(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
