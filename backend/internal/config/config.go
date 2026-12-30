package config

import (
	"log"
	"os"
	"strings"
	"time"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/buildinfo"
)

type Config struct {
	BackendVersion      string
	Edition             string
	EnabledFeatures     string
	DefaultTheme        string
	ListenAddr          string
	StoreBackend        string
	DatabaseHost        string
	DatabasePort        string
	DatabaseName        string
	DatabaseUser        string
	DatabasePassword    string
	DatabaseSSLMode     string
	KubernetesNamespace string
	WorkloadNamespace   string
	EnableK8sRuntime    bool
	RegistryPullSecret  string
	RegistryPushSecret  string
	AuthMode            string
	ServiceToken        string
	OIDCIssuerURL       string
	OIDCJWKSURL         string
	OIDCAudience        string
	// OIDCFrontendClientID is the client whose tokens must carry that audience.
	OIDCFrontendClientID string
	BootstrapAdminUser   string
	// ProductName is what this installation calls itself. Branding is runtime
	// configuration (ADR-015): the same binary serves every customer, and the
	// IDE assistant must not present itself as Noryx on a platform branded
	// otherwise.
	ProductName                      string
	BootstrapAdminEmail              string
	KeycloakBaseURL                  string
	KeycloakRealm                    string
	KeycloakAdminRealm               string
	KeycloakAdminUser                string
	KeycloakAdminPass                string
	OrganizationRequired             bool
	WorkspaceJupyterImage            string
	WorkspaceVSCodeImage             string
	WorkspaceRStudioImage            string
	WorkspaceRuntimeImage            string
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
	// WorkspaceMaxLifetime stops workspaces once they reach this age. Zero
	// disables the sweep, which is the default: reclaiming a user's workspace
	// is a policy decision an operator has to make deliberately.
	WorkspaceMaxLifetime time.Duration
	// PasswordLinkLifetime is how long an emailed "choose your password" link
	// stays valid.
	//
	// A fortnight, because the act this serves is usually an invitation rather
	// than a reset. A reset is pulled: somebody asked for it and is at their
	// screen, so a short window costs nothing. An invitation is pushed to
	// somebody who was not expecting it, and it has to survive a weekend, a
	// busy week, and an address that goes to spam before being found.
	//
	// Twelve hours read as generous until two invitations sent to a client on a
	// Thursday were opened the following Monday: both expired, the two testers
	// stayed out for three days, and nothing said so - the refusal appears only
	// in the realm events, which were not enabled. Seventy-two hours was the
	// first correction and still failed the week where nobody looks at a new
	// mailbox, so the rule is two weeks and it is the default rather than
	// something each installation has to remember.
	//
	// The window is a real exposure: whoever holds the link sets the password.
	// What makes seventy-two acceptable is that the link is single-use and
	// bound to one account, so the risk is a mailbox read by somebody else
	// during the window, not a key left lying around afterwards.
	PasswordLinkLifetime time.Duration
	// AlertWebhookURL receives operator alerts. Empty disables delivery.
	AlertWebhookURL string
	// AlertInstanceName names this platform in an alert, so an operator
	// watching several installations can tell them apart.
	AlertInstanceName             string
	WorkspaceProfilePVCAccessMode string
	WorkspaceProfilePVCMountPath  string
	ProjectFilesImage             string
	SecretsMasterKey              string
	MinIOEndpoint                 string
	MinIOAccessKey                string
	MinIOSecretKey                string
	MinIOUseSSL                   bool
	MinIORegion                   string
	HarborURL                     string
	BuildRegistryProject          string
	HarborUsername                string
	HarborPassword                string
	HarborInsecureSkipVerify      bool
	// HarborCAFile is the certificate to trust for the registry. Set, it turns
	// verification back on; unset, the platform falls back to whatever
	// HarborInsecureSkipVerify says.
	HarborCAFile                 string
	AssistantURL                 string
	AssistantInternalToken       string
	AssistantDeveloperSigningKey string
	AssistantPublicURL           string
	// Where the model gateway lives, and the credential to read its state.
	// Empty means this installation has no AI services, and the interface
	// hides them rather than showing a fault for something never installed.
	LLMaaSBaseURL string
	LLMaaSAPIKey  string
	// AssistantWorkspaceURL is the address a *workspace* reaches the assistant
	// at, which is not the address a browser uses: a pod cannot reach the
	// cluster's own public name - the packet leaves for the NAT address and
	// does not come back - so the IDE client is pointed at the in-cluster
	// service instead.
	AssistantWorkspaceURL string
	// PublicURL is the address users reach the platform at, used to check the
	// certificate actually served to them.
	PublicURL string
}

func Load() Config {
	// Stamped at link time; the environment variable only labels an unstamped
	// developer build and cannot mask a real one.
	backendVersion := buildinfo.Resolve(os.Getenv("NORYX_BACKEND_VERSION"))
	if backendVersion == "" {
		backendVersion = "0.5.161"
	}
	edition := os.Getenv("NORYX_EDITION")
	if edition == "" {
		edition = "community"
	}
	// Both spellings are read: the settings registry declares
	// NORYX_DEFAULT_THEME while deployments in the field set
	// NORYX_UI_DEFAULT_THEME, and a name mismatch is why this setting silently
	// did nothing. No fallback value: an unset default means "follow the
	// viewer", which is what an empty string tells the interface.
	defaultTheme := os.Getenv("NORYX_DEFAULT_THEME")
	if defaultTheme == "" {
		defaultTheme = os.Getenv("NORYX_UI_DEFAULT_THEME")
	}
	listenAddr := os.Getenv("NORYX_LISTEN_ADDR")
	if listenAddr == "" {
		listenAddr = ":8080"
	}
	storeBackend := os.Getenv("NORYX_STORE_BACKEND")
	if storeBackend == "" {
		storeBackend = "postgres"
	}

	// Deliberately not called an idle timeout: without an activity signal from
	// the workspace this is a maximum age, and naming it otherwise would
	// promise behaviour the platform cannot deliver (ADR-034).
	// 48h by default: long enough that a workspace left open over a weekend
	// survives, short enough that one forgotten before a holiday does not run
	// for a fortnight. Administrators override it per installation.
	workspaceMaxLifetime := 48 * time.Hour
	if raw := strings.TrimSpace(os.Getenv("NORYX_WORKSPACE_MAX_LIFETIME")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		switch {
		case err != nil:
			log.Printf("config: NORYX_WORKSPACE_MAX_LIFETIME=%q is not a duration, keeping the %s default", raw, workspaceMaxLifetime)
		case parsed < 0:
			log.Printf("config: NORYX_WORKSPACE_MAX_LIFETIME=%q is negative, keeping the %s default", raw, workspaceMaxLifetime)
		default:
			// An explicit zero disables the sweep entirely.
			workspaceMaxLifetime = parsed
		}
	}

	// See the field comment: a fortnight, so an invitation survives a weekend
	// and the week after it.
	passwordLinkLifetime := 336 * time.Hour
	if raw := strings.TrimSpace(os.Getenv("NORYX_PASSWORD_LINK_LIFETIME")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		switch {
		case err != nil:
			log.Printf("config: NORYX_PASSWORD_LINK_LIFETIME=%q is not a duration, keeping the %s default", raw, passwordLinkLifetime)
		case parsed <= 0:
			// Unlike the workspace sweep, zero is not a meaningful setting
			// here: a link valid for no time is a button that always fails.
			log.Printf("config: NORYX_PASSWORD_LINK_LIFETIME=%q is not positive, keeping the %s default", raw, passwordLinkLifetime)
		default:
			passwordLinkLifetime = parsed
		}
	}

	alertWebhookURL := strings.TrimSpace(os.Getenv("NORYX_ALERT_WEBHOOK_URL"))
	alertInstanceName := strings.TrimSpace(os.Getenv("NORYX_ALERT_INSTANCE_NAME"))

	namespace := os.Getenv("NORYX_KUBE_NAMESPACE")
	if namespace == "" {
		namespace = "noryx-ce"
	}
	workloadNamespace := os.Getenv("NORYX_WORKLOAD_NAMESPACE")
	if workloadNamespace == "" {
		workloadNamespace = namespace
	}

	pullSecret := os.Getenv("NORYX_REGISTRY_PULL_SECRET")
	if pullSecret == "" {
		pullSecret = "harbor-regcred"
	}

	pushSecret := os.Getenv("NORYX_REGISTRY_PUSH_SECRET")
	if pushSecret == "" {
		pushSecret = pullSecret
	}

	enableRuntime := os.Getenv("NORYX_ENABLE_K8S_RUNTIME") == "true"
	authMode := os.Getenv("NORYX_AUTH_MODE")
	if authMode == "" {
		authMode = "oidc"
	}

	oidcIssuer := os.Getenv("NORYX_OIDC_ISSUER_URL")
	if oidcIssuer == "" {
		oidcIssuer = "http://keycloak:8080/auth/realms/noryx"
	}

	keycloakBaseURL := os.Getenv("NORYX_KEYCLOAK_BASE_URL")
	if keycloakBaseURL == "" {
		keycloakBaseURL = "http://keycloak:8080/auth"
	}

	keycloakRealm := os.Getenv("NORYX_KEYCLOAK_REALM")
	if keycloakRealm == "" {
		keycloakRealm = "noryx"
	}

	keycloakAdminRealm := os.Getenv("NORYX_KEYCLOAK_ADMIN_REALM")
	if keycloakAdminRealm == "" {
		keycloakAdminRealm = "master"
	}

	keycloakAdminUser := os.Getenv("NORYX_KEYCLOAK_ADMIN_USER")
	if keycloakAdminUser == "" {
		keycloakAdminUser = "admin"
	}

	workspaceJupyterImage := os.Getenv("NORYX_WORKSPACE_JUPYTER_IMAGE")
	if workspaceJupyterImage == "" {
		workspaceJupyterImage = "harbor.example.local/noryx-environments/noryx-jupyter:0.1.1"
	}
	workspaceVSCodeImage := os.Getenv("NORYX_WORKSPACE_VSCODE_IMAGE")
	if workspaceVSCodeImage == "" {
		workspaceVSCodeImage = "harbor.example.local/noryx-environments/noryx-vscode:0.1.9"
	}
	workspaceRStudioImage := os.Getenv("NORYX_WORKSPACE_RSTUDIO_IMAGE")
	if workspaceRStudioImage == "" {
		workspaceRStudioImage = "harbor.example.local/noryx-environments/noryx-rstudio:0.1.1"
	}
	// The base for an application or a job with no image of its own. It hosts
	// no IDE, so it is offered as an environment and never as a workspace.
	workspaceRuntimeImage := os.Getenv("NORYX_WORKSPACE_RUNTIME_IMAGE")
	if workspaceRuntimeImage == "" {
		workspaceRuntimeImage = "harbor.example.local/noryx-environments/noryx-runtime:0.1.0"
	}
	workspaceCPU := os.Getenv("NORYX_WORKSPACE_CPU")
	if workspaceCPU == "" {
		workspaceCPU = "500m"
	}
	workspaceCPURequest := os.Getenv("NORYX_WORKSPACE_CPU_REQUEST")
	if workspaceCPURequest == "" {
		workspaceCPURequest = "250m"
	}
	workspaceMemory := os.Getenv("NORYX_WORKSPACE_MEMORY")
	if workspaceMemory == "" {
		workspaceMemory = "512Mi"
	}
	workspaceEphemeralStorageRequest := os.Getenv("NORYX_WORKSPACE_EPHEMERAL_STORAGE_REQUEST")
	if workspaceEphemeralStorageRequest == "" {
		workspaceEphemeralStorageRequest = "1Gi"
	}
	workspaceEphemeralStorageLimit := os.Getenv("NORYX_WORKSPACE_EPHEMERAL_STORAGE_LIMIT")
	if workspaceEphemeralStorageLimit == "" {
		workspaceEphemeralStorageLimit = "4Gi"
	}
	workspacePVCEnabled := os.Getenv("NORYX_WORKSPACE_PVC_ENABLED")
	if workspacePVCEnabled == "" {
		workspacePVCEnabled = "true"
	}
	workspacePVCClass := os.Getenv("NORYX_WORKSPACE_PVC_STORAGE_CLASS")
	if workspacePVCClass == "" {
		workspacePVCClass = "longhorn"
	}
	// Two gigabytes, where it used to be ten. Longhorn schedules on what a
	// volume claims rather than on what it holds, so a default nobody fills is
	// a reservation taken from every workspace that comes after it - see the
	// manifest, where the same number carries the incident that changed it.
	workspacePVCSize := os.Getenv("NORYX_WORKSPACE_PVC_SIZE")
	if workspacePVCSize == "" {
		workspacePVCSize = "2Gi"
	}
	// The extract cache: one volume for the installation, holding objects by
	// path so two teams working on the same modality fetch them once. Sized
	// for a working set rather than for a bucket - a whole-study ANTERION
	// extract measured 33.6 GiB on 2026-09-26, a PLEXELITE one 267.
	// Le nouveau nom, et l ancien en repli.
	//
	// Renommer une variable d environnement sans filet ne casse rien de
	// visible : la valeur disparait et le defaut prend sa place. Le cache
	// serait retombe de ce qui est pose sur EMSE a 50 Gi, et personne ne
	// l aurait su avant qu un montage manque de place.
	extractCacheSize := os.Getenv("NORYX_EXTRACT_CACHE_SIZE")
	if extractCacheSize == "" {
		extractCacheSize = os.Getenv("NORYX_COHORT_CACHE_SIZE")
	}
	if extractCacheSize == "" {
		extractCacheSize = "50Gi"
	}
	extractCacheClass := os.Getenv("NORYX_EXTRACT_CACHE_CLASS")
	if extractCacheClass == "" {
		extractCacheClass = os.Getenv("NORYX_COHORT_CACHE_CLASS")
	}
	if extractCacheClass == "" {
		extractCacheClass = os.Getenv("NORYX_WORKSPACE_PVC_CLASS")
	}

	workspacePVCAccessMode := os.Getenv("NORYX_WORKSPACE_PVC_ACCESS_MODE")
	if workspacePVCAccessMode == "" {
		workspacePVCAccessMode = "ReadWriteMany"
	}
	workspacePVCMountPath := os.Getenv("NORYX_WORKSPACE_PVC_MOUNT_PATH")
	if workspacePVCMountPath == "" {
		workspacePVCMountPath = "/mnt"
	}
	workspaceProfilePVCEnabled := os.Getenv("NORYX_WORKSPACE_PROFILE_PVC_ENABLED")
	if workspaceProfilePVCEnabled == "" {
		workspaceProfilePVCEnabled = "true"
	}
	workspaceProfilePVCClass := os.Getenv("NORYX_WORKSPACE_PROFILE_PVC_STORAGE_CLASS")
	if workspaceProfilePVCClass == "" {
		workspaceProfilePVCClass = "longhorn"
	}
	workspaceProfilePVCSize := os.Getenv("NORYX_WORKSPACE_PROFILE_PVC_SIZE")
	if workspaceProfilePVCSize == "" {
		workspaceProfilePVCSize = "5Gi"
	}
	workspaceProfilePVCAccessMode := os.Getenv("NORYX_WORKSPACE_PROFILE_PVC_ACCESS_MODE")
	if workspaceProfilePVCAccessMode == "" {
		workspaceProfilePVCAccessMode = "ReadWriteMany"
	}
	workspaceProfilePVCMountPath := os.Getenv("NORYX_WORKSPACE_PROFILE_PVC_MOUNT_PATH")
	if workspaceProfilePVCMountPath == "" {
		workspaceProfilePVCMountPath = "/home/noryx/.noryx-profile"
	}
	projectFilesImage := os.Getenv("NORYX_PROJECT_FILES_IMAGE")
	if projectFilesImage == "" {
		projectFilesImage = "harbor.example.local/noryx-ce/noryx-backend:0.5.161-dev"
	}
	minioEndpoint := os.Getenv("NORYX_MINIO_ENDPOINT")
	if minioEndpoint == "" {
		minioEndpoint = "minio:9000"
	}
	minioAccessKey := os.Getenv("NORYX_MINIO_ACCESS_KEY")
	if minioAccessKey == "" {
		minioAccessKey = "noryx"
	}
	minioRegion := os.Getenv("NORYX_MINIO_REGION")
	if minioRegion == "" {
		minioRegion = "us-east-1"
	}
	harborURL := os.Getenv("NORYX_HARBOR_URL")
	if harborURL == "" {
		harborURL = "https://harbor.example.local"
	}

	return Config{
		BackendVersion:                   backendVersion,
		Edition:                          edition,
		EnabledFeatures:                  os.Getenv("NORYX_ENABLED_FEATURES"),
		DefaultTheme:                     defaultTheme,
		ListenAddr:                       listenAddr,
		StoreBackend:                     storeBackend,
		DatabaseHost:                     os.Getenv("NORYX_DATABASE_HOST"),
		DatabasePort:                     os.Getenv("NORYX_DATABASE_PORT"),
		DatabaseName:                     os.Getenv("NORYX_DATABASE_NAME"),
		DatabaseUser:                     os.Getenv("NORYX_DATABASE_USER"),
		DatabasePassword:                 os.Getenv("NORYX_DATABASE_PASSWORD"),
		DatabaseSSLMode:                  os.Getenv("NORYX_DATABASE_SSLMODE"),
		KubernetesNamespace:              namespace,
		WorkloadNamespace:                workloadNamespace,
		EnableK8sRuntime:                 enableRuntime,
		RegistryPullSecret:               pullSecret,
		RegistryPushSecret:               pushSecret,
		AuthMode:                         authMode,
		ServiceToken:                     strings.TrimSpace(os.Getenv("NORYX_SERVICE_TOKEN")),
		OIDCIssuerURL:                    oidcIssuer,
		OIDCJWKSURL:                      os.Getenv("NORYX_OIDC_JWKS_URL"),
		OIDCAudience:                     os.Getenv("NORYX_OIDC_AUDIENCE"),
		OIDCFrontendClientID:             firstNonEmpty(os.Getenv("NORYX_OIDC_FRONTEND_CLIENT_ID"), "noryx-frontend"),
		BootstrapAdminUser:               os.Getenv("NORYX_BOOTSTRAP_ADMIN_USER"),
		ProductName:                      firstNonEmpty(os.Getenv("NORYX_PRODUCT_NAME"), "Noryx"),
		BootstrapAdminEmail:              os.Getenv("NORYX_BOOTSTRAP_ADMIN_EMAIL"),
		KeycloakBaseURL:                  keycloakBaseURL,
		KeycloakRealm:                    keycloakRealm,
		KeycloakAdminRealm:               keycloakAdminRealm,
		KeycloakAdminUser:                keycloakAdminUser,
		KeycloakAdminPass:                os.Getenv("NORYX_KEYCLOAK_ADMIN_PASSWORD"),
		OrganizationRequired:             os.Getenv("NORYX_ORGANIZATION_REQUIRED") == "true",
		WorkspaceJupyterImage:            workspaceJupyterImage,
		WorkspaceVSCodeImage:             workspaceVSCodeImage,
		WorkspaceRStudioImage:            workspaceRStudioImage,
		WorkspaceRuntimeImage:            workspaceRuntimeImage,
		WorkspaceCPU:                     workspaceCPU,
		WorkspaceCPURequest:              workspaceCPURequest,
		WorkspaceMemory:                  workspaceMemory,
		WorkspaceEphemeralStorageRequest: workspaceEphemeralStorageRequest,
		WorkspaceEphemeralStorageLimit:   workspaceEphemeralStorageLimit,
		WorkspacePVCEnabled:              workspacePVCEnabled == "true",
		WorkspacePVCClass:                workspacePVCClass,
		WorkspacePVCSize:                 workspacePVCSize,
		ExtractCacheSize:                 extractCacheSize,
		ExtractCacheClass:                extractCacheClass,
		WorkspacePVCAccessMode:           workspacePVCAccessMode,
		WorkspacePVCMountPath:            workspacePVCMountPath,
		WorkspaceProfilePVCEnabled:       workspaceProfilePVCEnabled == "true",
		WorkspaceProfilePVCClass:         workspaceProfilePVCClass,
		WorkspaceProfilePVCSize:          workspaceProfilePVCSize,
		WorkspaceMaxLifetime:             workspaceMaxLifetime,
		PasswordLinkLifetime:             passwordLinkLifetime,
		AlertWebhookURL:                  alertWebhookURL,
		AlertInstanceName:                alertInstanceName,
		WorkspaceProfilePVCAccessMode:    workspaceProfilePVCAccessMode,
		WorkspaceProfilePVCMountPath:     workspaceProfilePVCMountPath,
		ProjectFilesImage:                projectFilesImage,
		SecretsMasterKey:                 os.Getenv("NORYX_SECRETS_MASTER_KEY"),
		MinIOEndpoint:                    minioEndpoint,
		MinIOAccessKey:                   minioAccessKey,
		MinIOSecretKey:                   os.Getenv("NORYX_MINIO_SECRET_KEY"),
		MinIOUseSSL:                      os.Getenv("NORYX_MINIO_USE_SSL") == "true",
		MinIORegion:                      minioRegion,
		HarborURL:                        harborURL,
		BuildRegistryProject:             strings.TrimSpace(os.Getenv("NORYX_BUILD_REGISTRY_PROJECT")),
		HarborUsername:                   os.Getenv("NORYX_HARBOR_USERNAME"),
		HarborPassword:                   os.Getenv("NORYX_HARBOR_PASSWORD"),
		HarborInsecureSkipVerify:         os.Getenv("NORYX_HARBOR_INSECURE_SKIP_VERIFY") == "true",
		HarborCAFile:                     strings.TrimSpace(os.Getenv("NORYX_HARBOR_CA_FILE")),
		AssistantURL:                     os.Getenv("NORYX_ASSISTANT_URL"),
		AssistantInternalToken:           os.Getenv("NORYX_ASSISTANT_INTERNAL_TOKEN"),
		AssistantDeveloperSigningKey:     os.Getenv("NORYX_ASSISTANT_DEVELOPER_SIGNING_KEY"),
		AssistantPublicURL:               os.Getenv("NORYX_ASSISTANT_PUBLIC_URL"),
		LLMaaSBaseURL:                    strings.TrimRight(strings.TrimSpace(os.Getenv("NORYX_LLMAAS_BASE_URL")), "/"),
		LLMaaSAPIKey:                     strings.TrimSpace(os.Getenv("NORYX_LLMAAS_API_KEY")),
		AssistantWorkspaceURL: firstNonEmpty(
			os.Getenv("NORYX_ASSISTANT_WORKSPACE_URL"),
			"http://noryx-backend."+namespace+".svc.cluster.local:8080",
		),
		// Falls back to the assistant public URL, which is the same address on
		// every deployment that sets it, so this works before anyone updates
		// a manifest.
		PublicURL: firstNonEmpty(os.Getenv("NORYX_PUBLIC_URL"), os.Getenv("NORYX_ASSISTANT_PUBLIC_URL")),
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
