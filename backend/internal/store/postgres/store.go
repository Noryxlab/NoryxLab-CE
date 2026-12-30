package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/access"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/app"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/audit"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/backup"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/build"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/dataset"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/datasource"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/egress"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/hardware"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/job"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/ontology"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/pod"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/project"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/projectvar"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/quota"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/repository"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/secret"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/session"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/storageendpoint"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/usage"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/workspace"
	storepkg "github.com/Noryxlab/NoryxLab-CE/backend/internal/store"
	_ "github.com/lib/pq"
)

type Config struct {
	Host            string
	Port            string
	DBName          string
	User            string
	Password        string
	SSLMode         string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}

type Store struct {
	db *sql.DB
}

func New(cfg Config) (*Store, error) {
	if strings.TrimSpace(cfg.Host) == "" {
		return nil, errors.New("database host is required")
	}
	if strings.TrimSpace(cfg.Port) == "" {
		cfg.Port = "5432"
	}
	if strings.TrimSpace(cfg.DBName) == "" {
		cfg.DBName = "noryx"
	}
	if strings.TrimSpace(cfg.User) == "" {
		cfg.User = "noryx"
	}
	if strings.TrimSpace(cfg.SSLMode) == "" {
		cfg.SSLMode = "disable"
	}
	if cfg.MaxOpenConns <= 0 {
		cfg.MaxOpenConns = 20
	}
	if cfg.MaxIdleConns <= 0 {
		cfg.MaxIdleConns = 5
	}
	if cfg.ConnMaxLifetime <= 0 {
		cfg.ConnMaxLifetime = 30 * time.Minute
	}

	dsn := fmt.Sprintf("host=%s port=%s dbname=%s user=%s password=%s sslmode=%s",
		cfg.Host,
		cfg.Port,
		cfg.DBName,
		cfg.User,
		cfg.Password,
		cfg.SSLMode,
	)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}

	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// migrationStatements is the schema, in the order it is applied.
//
// Named and returned rather than built inline so a test can read it without a
// database. Order is the whole correctness of this list: an ALTER that sits
// above the CREATE of its own table runs happily on every installation that
// already has the table, and refuses to start on a fresh one. Only a first
// install would ever find out, which is the worst possible moment.
func migrationStatements() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS projects (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			owner_type TEXT NOT NULL DEFAULT 'user',
			owner_id TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`ALTER TABLE projects ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE projects ADD COLUMN IF NOT EXISTS owner_type TEXT NOT NULL DEFAULT 'user'`,
		`ALTER TABLE projects ADD COLUMN IF NOT EXISTS owner_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE projects ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`,
		// Empty means "follow the platform default", so every project that
		// existed before this column keeps the size it already had.
		`ALTER TABLE projects ADD COLUMN IF NOT EXISTS workspace_storage_size TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS access_roles (
			project_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			role TEXT NOT NULL,
			PRIMARY KEY (project_id, user_id)
		)`,
		`CREATE TABLE IF NOT EXISTS access_organization_roles (
			project_id TEXT NOT NULL,
			organization_id TEXT NOT NULL,
			role TEXT NOT NULL,
			PRIMARY KEY (project_id, organization_id)
		)`,
		// What each dataset holds, measured out of band.
		//
		// The home page used to walk the buckets while somebody waited for the
		// page, which is why it carried a deadline, stopped halfway on large
		// ones, and skipped regulated datasets entirely - the figure was
		// partial by construction and could never say how partial. Walking
		// them once a night costs nobody anything and produces a complete
		// total; the page reads a row.
		//
		// failure is kept alongside rather than dropping the row: a dataset
		// that could not be measured is a fact, and an absent row and an
		// unreadable one would otherwise look the same.
		`CREATE TABLE IF NOT EXISTS dataset_sizes (
			dataset_id TEXT PRIMARY KEY,
			bytes BIGINT NOT NULL DEFAULT 0,
			objects BIGINT NOT NULL DEFAULT 0,
			measured_at TIMESTAMPTZ NOT NULL,
			failure TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS usage_samples (
			project_id TEXT NOT NULL,
			at TIMESTAMPTZ NOT NULL,
			vcpu DOUBLE PRECISION NOT NULL,
			memory_gib DOUBLE PRECISION NOT NULL,
			workspaces INTEGER NOT NULL,
			jobs INTEGER NOT NULL,
			PRIMARY KEY (project_id, at)
		)`,
		`ALTER TABLE usage_samples ADD COLUMN IF NOT EXISTS apps INTEGER NOT NULL DEFAULT 0`,
		// Every query is "this project, this window", so the index follows the
		// question rather than the table.
		`CREATE INDEX IF NOT EXISTS usage_samples_at ON usage_samples (at)`,
		`CREATE TABLE IF NOT EXISTS project_quotas (
			project_id TEXT PRIMARY KEY,
			max_vcpu DOUBLE PRECISION NOT NULL DEFAULT 0,
			max_memory_gib DOUBLE PRECISION NOT NULL DEFAULT 0,
			max_workspaces INTEGER NOT NULL DEFAULT 0,
			max_jobs INTEGER NOT NULL DEFAULT 0,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		// The tier a workload runs on, kept on the record so a quota can be
		// checked without asking Kubernetes what it is running - and so usage
		// can be accounted for later without a second source of truth.
		`CREATE TABLE IF NOT EXISTS hardware_tiers (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			cpu_request TEXT NOT NULL,
			cpu_limit TEXT NOT NULL,
			memory_request TEXT NOT NULL,
			memory_limit TEXT NOT NULL,
			ephemeral_request TEXT NOT NULL DEFAULT '64Mi',
			ephemeral_limit TEXT NOT NULL DEFAULT '4Gi',
			is_default BOOLEAN NOT NULL DEFAULT FALSE,
			position INTEGER NOT NULL DEFAULT 0
		)`,
		// At most one default. Enforced here rather than in the handler,
		// because two defaults would make the preselected size depend on row
		// order - a bug nobody would think to look for.
		`CREATE UNIQUE INDEX IF NOT EXISTS hardware_tiers_single_default ON hardware_tiers ((is_default)) WHERE is_default`,
		`CREATE TABLE IF NOT EXISTS api_tokens (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			name TEXT NOT NULL DEFAULT '',
			secret_hash BYTEA NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			expires_at TIMESTAMPTZ,
			revoked_at TIMESTAMPTZ,
			last_used_at TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS api_tokens_user ON api_tokens (user_id)`,
		// Empty means unrestricted, which is what every token issued before
		// scopes existed is - and must remain, or an upgrade breaks a pipeline
		// nobody connected to this change.
		`ALTER TABLE api_tokens ADD COLUMN IF NOT EXISTS scopes TEXT NOT NULL DEFAULT ''`,
		// A token that belongs to a project rather than to the person who made
		// it. Empty is the ordinary personal token, which is every token that
		// existed before this column.
		`ALTER TABLE api_tokens ADD COLUMN IF NOT EXISTS project_id TEXT NOT NULL DEFAULT ''`,
		// Which platform component holds this credential, empty for a person's
		// token. Added with the column rather than only in the struct: a field
		// the schema does not know is a field that is written, never read back,
		// and silently turns every component token into a nameless personal one.
		`ALTER TABLE api_tokens ADD COLUMN IF NOT EXISTS component TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS builds (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			git_repository TEXT NOT NULL,
			git_ref TEXT NOT NULL,
			dockerfile_path TEXT NOT NULL,
			dockerfile_content TEXT NOT NULL DEFAULT '',
			context_path TEXT NOT NULL,
			destination_image TEXT NOT NULL,
			job_name TEXT NOT NULL,
			status TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL
		)`,
		`ALTER TABLE builds ADD COLUMN IF NOT EXISTS dockerfile_content TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE builds ADD COLUMN IF NOT EXISTS name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE builds ADD COLUMN IF NOT EXISTS commit_sha TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE builds ADD COLUMN IF NOT EXISTS image_digest TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE builds ADD COLUMN IF NOT EXISTS failure_reason TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS apps (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			owner_user_id TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT 'app',
			name TEXT NOT NULL,
			slug TEXT NOT NULL UNIQUE,
			image TEXT NOT NULL,
			command_json JSONB,
			args_json JSONB,
			port INTEGER NOT NULL,
			pod_name TEXT NOT NULL,
			service_name TEXT NOT NULL,
			status TEXT NOT NULL,
			access_url TEXT NOT NULL,
			access_mode TEXT NOT NULL DEFAULT 'project',
			allowed_users_json JSONB NOT NULL DEFAULT '[]',
			allowed_organizations_json JSONB NOT NULL DEFAULT '[]',
			created_at TIMESTAMPTZ NOT NULL
		)`,
		`ALTER TABLE apps ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'app'`,
		`ALTER TABLE apps ADD COLUMN IF NOT EXISTS owner_user_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE apps ADD COLUMN IF NOT EXISTS owner_type TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE apps ADD COLUMN IF NOT EXISTS owner_id TEXT NOT NULL DEFAULT ''`,
		// Everything that exists today belongs to the person who launched it,
		// which is exactly the state ADR-039 exists to let an installation
		// leave - so the backfill says so plainly rather than guessing.
		`UPDATE apps SET owner_type='user', owner_id=owner_user_id WHERE owner_type='' AND owner_user_id<>''`,
		`ALTER TABLE apps ADD COLUMN IF NOT EXISTS access_mode TEXT NOT NULL DEFAULT 'project'`,
		`ALTER TABLE apps ADD COLUMN IF NOT EXISTS allowed_users_json JSONB NOT NULL DEFAULT '[]'`,
		`ALTER TABLE apps ADD COLUMN IF NOT EXISTS allowed_organizations_json JSONB NOT NULL DEFAULT '[]'`,
		`ALTER TABLE apps ADD COLUMN IF NOT EXISTS published BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE apps ADD COLUMN IF NOT EXISTS active_revision INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE apps ADD COLUMN IF NOT EXISTS published_at TIMESTAMPTZ`,
		`CREATE TABLE IF NOT EXISTS app_revisions (
			id TEXT PRIMARY KEY,
			app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
			revision_number INTEGER NOT NULL,
			snapshot_json JSONB NOT NULL,
			runtime_manifest_json JSONB NOT NULL,
			published_by TEXT NOT NULL,
			published_at TIMESTAMPTZ NOT NULL,
			active BOOLEAN NOT NULL DEFAULT FALSE,
			UNIQUE(app_id, revision_number)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_app_revisions_app ON app_revisions (app_id, revision_number DESC)`,
		`UPDATE apps a SET owner_user_id=(SELECT ar.user_id FROM access_roles ar WHERE ar.project_id=a.project_id AND ar.role='admin' ORDER BY ar.user_id LIMIT 1) WHERE a.owner_user_id=''`,
		`CREATE TABLE IF NOT EXISTS pods (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			pod_name TEXT NOT NULL,
			image TEXT NOT NULL,
			command_json JSONB,
			args_json JSONB,
			env_json JSONB,
			status TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS workspaces (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			name TEXT NOT NULL,
			image TEXT NOT NULL,
			pod_name TEXT NOT NULL,
			service_name TEXT NOT NULL,
			pvc_name TEXT,
			pvc_class TEXT,
			pvc_size TEXT,
			pvc_mount_path TEXT,
			cpu TEXT,
			memory TEXT,
			status TEXT NOT NULL,
			access_url TEXT,
			access_token TEXT,
				created_at TIMESTAMPTZ NOT NULL
			)`,
		`CREATE TABLE IF NOT EXISTS jobs (
				id TEXT PRIMARY KEY,
				project_id TEXT NOT NULL,
				name TEXT NOT NULL,
				image TEXT NOT NULL,
				command_json JSONB,
				args_json JSONB,
				job_name TEXT NOT NULL,
				status TEXT NOT NULL,
				result TEXT NOT NULL DEFAULT '',
				completed_at TIMESTAMPTZ NULL,
				created_at TIMESTAMPTZ NOT NULL
			)`,
		// After the tables they alter, not before. On an existing database the
		// order made no difference; on a fresh one the platform refused to start
		// with `relation "jobs" does not exist`. Every new installation would
		// have failed, and no upgrade would ever have shown it.
		`ALTER TABLE jobs ADD COLUMN IF NOT EXISTS hardware_tier TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE jobs ADD COLUMN IF NOT EXISTS image_digest TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS image_digest TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE workspaces ADD COLUMN IF NOT EXISTS owner_user_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE jobs ADD COLUMN IF NOT EXISTS owner_user_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE apps ADD COLUMN IF NOT EXISTS hardware_tier TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE jobs ADD COLUMN IF NOT EXISTS result TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE jobs ADD COLUMN IF NOT EXISTS completed_at TIMESTAMPTZ NULL`,
		// Les extraits qu'un run a lus, et les depots qu'il a clones.
		//
		// Le code les posait sur l'enregistrement depuis des mois, avec le
		// commentaire qui dit pourquoi - « c'est ce qui permet de rejouer un
		// calcul sur les memes octets dans deux ans » - et l'insertion ne les
		// portait pas. La provenance etait donc exacte en memoire et perdue au
		// premier rechargement, sans que rien ne le signale.
		`ALTER TABLE jobs ADD COLUMN IF NOT EXISTS extracts_json JSONB NOT NULL DEFAULT '[]'::jsonb`,
		`ALTER TABLE jobs ADD COLUMN IF NOT EXISTS repositories_json JSONB NOT NULL DEFAULT '[]'::jsonb`,
		`ALTER TABLE jobs ADD COLUMN IF NOT EXISTS rerun_of TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE jobs ADD COLUMN IF NOT EXISTS divergences_json JSONB NOT NULL DEFAULT '[]'::jsonb`,
		// Ce qu'un projet a le droit de consommer dans un mois.
		//
		// La consommation n'est pas stockee a cote : elle se calcule depuis
		// usage_samples, pour qu'il n'y ait jamais deux chiffres a tenir a jour
		// dont on ne saurait lequel croire.
		// Ce qu'un dataset portait a un instant : un manifeste, pas une copie.
		// Les octets restent ou ils sont - voir le paquet snapshot.
		// Un graphe de jobs, et ses executions. Le nom « flow » distingue ce
		// qui calcule de ce qu'un agent execute (workflow, ADR-046) : deux
		// choses portant le meme nom seraient confondues au premier debogage.
		`CREATE TABLE IF NOT EXISTS flows (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			owner_user_id TEXT NOT NULL DEFAULT '',
			steps_json JSONB NOT NULL DEFAULT '[]'::jsonb,
			max_parallel INTEGER NOT NULL DEFAULT 3,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`,
		`CREATE INDEX IF NOT EXISTS flows_by_project ON flows (project_id, name)`,
		`CREATE TABLE IF NOT EXISTS flow_runs (
			id TEXT PRIMARY KEY,
			flow_id TEXT NOT NULL,
			project_id TEXT NOT NULL,
			status TEXT NOT NULL,
			started_by TEXT NOT NULL DEFAULT '',
			started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			finished_at TIMESTAMPTZ NULL,
			resume_of TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS flow_runs_by_flow ON flow_runs (flow_id, started_at DESC)`,
		// L'etat de chaque etape vit ici et non dans un processus : un
		// ordonnanceur qui garderait le graphe en memoire le perdrait a la
		// prochaine livraison, a mi-course, avec des pods encore en vol.
		`CREATE TABLE IF NOT EXISTS flow_step_runs (
			run_id TEXT NOT NULL REFERENCES flow_runs(id) ON DELETE CASCADE,
			step_key TEXT NOT NULL,
			status TEXT NOT NULL,
			job_id TEXT NOT NULL DEFAULT '',
			started_at TIMESTAMPTZ NULL,
			finished_at TIMESTAMPTZ NULL,
			reason TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (run_id, step_key)
		)`,
		`CREATE TABLE IF NOT EXISTS dataset_snapshots (
			id TEXT PRIMARY KEY,
			dataset_id TEXT NOT NULL,
			label TEXT NOT NULL DEFAULT '',
			taken_by TEXT NOT NULL DEFAULT '',
			taken_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			objects BIGINT NOT NULL DEFAULT 0,
			total_size BIGINT NOT NULL DEFAULT 0,
			copy_dataset_id TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS dataset_snapshots_dataset ON dataset_snapshots (dataset_id, taken_at DESC)`,
		`CREATE TABLE IF NOT EXISTS dataset_snapshot_objects (
			snapshot_id TEXT NOT NULL REFERENCES dataset_snapshots(id) ON DELETE CASCADE,
			path TEXT NOT NULL,
			size BIGINT NOT NULL DEFAULT 0,
			etag TEXT NOT NULL DEFAULT '',
			last_modified TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (snapshot_id, path)
		)`,
		`CREATE TABLE IF NOT EXISTS project_budgets (
			project_id TEXT PRIMARY KEY,
			vcpu_hours DOUBLE PRECISION NOT NULL DEFAULT 0,
			updated_by TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`,
		// Ce qui a deja ete annonce, pour ne pas le redire a chaque passage de la
		// veille. La cle primaire est la garantie : l'insertion est la decision.
		`CREATE TABLE IF NOT EXISTS project_budget_alerts (
			project_id TEXT NOT NULL,
			period TIMESTAMPTZ NOT NULL,
			threshold INTEGER NOT NULL,
			announced_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (project_id, period, threshold)
		)`,
		`CREATE TABLE IF NOT EXISTS sessions (
			token TEXT PRIMARY KEY,
			identity TEXT NOT NULL,
			expires_at TIMESTAMPTZ NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS audit_events (
			id TEXT PRIMARY KEY,
			occurred_at TIMESTAMPTZ NOT NULL,
			actor_user_id TEXT NOT NULL,
			actor_ip TEXT NOT NULL,
			actor_user_agent TEXT NOT NULL,
			action TEXT NOT NULL,
			resource_type TEXT NOT NULL,
			resource_id TEXT NOT NULL,
			project_id TEXT NOT NULL,
			outcome TEXT NOT NULL,
			error_code TEXT NOT NULL,
			details_json JSONB NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_occurred_at ON audit_events (occurred_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_actor_user_id ON audit_events (actor_user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_project_id ON audit_events (project_id)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_events_action ON audit_events (action)`,
		`CREATE TABLE IF NOT EXISTS egress_rules (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			requester_id TEXT NOT NULL,
			subject_type TEXT NOT NULL DEFAULT 'user',
			subject_id TEXT NOT NULL DEFAULT '',
			profile TEXT NOT NULL,
			destination TEXT NOT NULL,
			port INTEGER NOT NULL,
			protocol TEXT NOT NULL,
			workload_types_json JSONB NOT NULL DEFAULT '[]',
			justification TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			reviewer_id TEXT NOT NULL DEFAULT '',
			decision_note TEXT NOT NULL DEFAULT '',
			expires_at TIMESTAMPTZ NULL,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		`ALTER TABLE egress_rules ADD COLUMN IF NOT EXISTS subject_type TEXT NOT NULL DEFAULT 'user'`,
		`ALTER TABLE egress_rules ADD COLUMN IF NOT EXISTS subject_id TEXT NOT NULL DEFAULT ''`,
		`UPDATE egress_rules SET subject_id=requester_id WHERE subject_id=''`,
		`CREATE INDEX IF NOT EXISTS idx_egress_rules_project ON egress_rules (project_id)`,
		`CREATE INDEX IF NOT EXISTS idx_egress_rules_subject ON egress_rules (subject_type, subject_id)`,
		`CREATE INDEX IF NOT EXISTS idx_egress_rules_status ON egress_rules (status)`,
		`CREATE TABLE IF NOT EXISTS project_variables (
			project_id TEXT NOT NULL,
			name TEXT NOT NULL,
			value_encrypted TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			updated_by TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (project_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS user_secrets (
			id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			name TEXT NOT NULL,
			type TEXT NOT NULL,
			value_encrypted TEXT NOT NULL,
			expires_at TIMESTAMPTZ NULL,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (user_id, name)
		)`,
		`CREATE TABLE IF NOT EXISTS datasets (
			id TEXT PRIMARY KEY,
			owner_user_id TEXT NOT NULL,
			name TEXT NOT NULL,
			description TEXT NOT NULL,
			bucket TEXT NOT NULL,
			prefix TEXT NOT NULL,
			provider TEXT NOT NULL DEFAULT 'minio',
			classification TEXT NOT NULL DEFAULT 'non-hds',
			endpoint TEXT NOT NULL DEFAULT '',
			region TEXT NOT NULL DEFAULT '',
			credential_name TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		`ALTER TABLE datasets ADD COLUMN IF NOT EXISTS provider TEXT NOT NULL DEFAULT 'minio'`,
		`ALTER TABLE datasets ADD COLUMN IF NOT EXISTS classification TEXT NOT NULL DEFAULT 'non-hds'`,
		`ALTER TABLE datasets ADD COLUMN IF NOT EXISTS endpoint TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE datasets ADD COLUMN IF NOT EXISTS region TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE datasets ADD COLUMN IF NOT EXISTS credential_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE datasets ADD COLUMN IF NOT EXISTS owner_type TEXT NOT NULL DEFAULT 'user'`,
		`ALTER TABLE datasets ADD COLUMN IF NOT EXISTS owner_id TEXT NOT NULL DEFAULT ''`,
		// Comment lire les chemins de ce dataset : quel niveau porte le sujet,
		// la visite, la modalite. Nul pour tout ce qui existe, ce qui veut
		// dire "la regle compilee en dur", celle que ces datasets ont deja
		// utilisee.
		`ALTER TABLE datasets ADD COLUMN IF NOT EXISTS path_layout_json JSONB`,
		`ALTER TABLE datasets ADD COLUMN IF NOT EXISTS credential_user_id TEXT NOT NULL DEFAULT ''`,
		`UPDATE datasets SET owner_id=owner_user_id WHERE owner_id=''`,
		`UPDATE datasets SET credential_user_id=owner_user_id WHERE credential_user_id=''`,
		`CREATE TABLE IF NOT EXISTS dataset_access (
			dataset_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			role TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (dataset_id, user_id)
		)`,
		`ALTER TABLE dataset_access ADD COLUMN IF NOT EXISTS subject_type TEXT NOT NULL DEFAULT 'user'`,
		`ALTER TABLE dataset_access ADD COLUMN IF NOT EXISTS subject_id TEXT NOT NULL DEFAULT ''`,
		`UPDATE dataset_access SET subject_id=user_id WHERE subject_id=''`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_dataset_access_subject ON dataset_access (dataset_id, subject_type, subject_id)`,
		`CREATE TABLE IF NOT EXISTS datasources (
			id TEXT PRIMARY KEY,
			owner_user_id TEXT NOT NULL,
			name TEXT NOT NULL,
			type TEXT NOT NULL,
			host TEXT NOT NULL,
			port INTEGER NOT NULL,
			database_name TEXT NOT NULL,
			username TEXT NOT NULL,
			password_secret TEXT NOT NULL,
			ssl_mode TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'external'`,
		// Les droits accordes sur un connecteur : le dernier objet du
		// catalogue qu'on ne pouvait pas partager, si bien qu'une equipe
		// travaillant sur la meme base en declarait un chacun, meme hote,
		// memes identifiants, recopies a la main.
		`CREATE TABLE IF NOT EXISTS datasource_access (
			datasource_id TEXT NOT NULL REFERENCES datasources(id) ON DELETE CASCADE,
			subject_type TEXT NOT NULL,
			subject_id TEXT NOT NULL,
			role TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (datasource_id, subject_type, subject_id)
		)`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS service_definition_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS image TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS dockerfile TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS system BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS pod_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS service_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS pvc_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS storage_size TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS hardware_tier TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS repositories (
			id TEXT PRIMARY KEY,
			owner_user_id TEXT NOT NULL,
			name TEXT NOT NULL,
			url TEXT NOT NULL,
			default_ref TEXT NOT NULL,
			auth_secret_name TEXT NOT NULL,
			auth_type TEXT NOT NULL DEFAULT 'none',
			git_author_name TEXT NOT NULL DEFAULT '',
			git_author_email TEXT NOT NULL DEFAULT '',
			reachable BOOLEAN NOT NULL DEFAULT FALSE,
			validation_error TEXT NOT NULL DEFAULT '',
			last_validated_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			token_excess_scopes TEXT NOT NULL DEFAULT ''
		)`,
		// After the table, never before it: an ALTER that runs first fails on
		// an empty database, which is every new installation.
		`ALTER TABLE repositories ADD COLUMN IF NOT EXISTS token_excess_scopes TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE repositories ADD COLUMN IF NOT EXISTS auth_type TEXT NOT NULL DEFAULT 'none'`,
		`ALTER TABLE repositories ADD COLUMN IF NOT EXISTS git_author_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE repositories ADD COLUMN IF NOT EXISTS git_author_email TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE repositories ADD COLUMN IF NOT EXISTS reachable BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE repositories ADD COLUMN IF NOT EXISTS validation_error TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE repositories ADD COLUMN IF NOT EXISTS last_validated_at TIMESTAMPTZ`,
		`CREATE TABLE IF NOT EXISTS project_datasets (
			project_id TEXT NOT NULL,
			dataset_id TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (project_id, dataset_id)
		)`,
		`CREATE TABLE IF NOT EXISTS project_repositories (
			project_id TEXT NOT NULL,
			repository_id TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (project_id, repository_id)
		)`,
		`CREATE TABLE IF NOT EXISTS project_datasources (
			project_id TEXT NOT NULL,
			datasource_id TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (project_id, datasource_id)
		)`,
		`CREATE TABLE IF NOT EXISTS project_ontologies (
			project_id TEXT PRIMARY KEY,
			dataset_id TEXT NOT NULL,
			manifest_json JSONB NOT NULL,
			generated_by TEXT NOT NULL,
			generated_at TIMESTAMPTZ NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ontologies (
			id TEXT PRIMARY KEY,
			owner_user_id TEXT NOT NULL,
			owner_type TEXT NOT NULL DEFAULT 'user',
			owner_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			source_type TEXT NOT NULL,
			source_id TEXT NOT NULL,
			source_name TEXT NOT NULL DEFAULT '',
			inference_profile TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'active',
			manifest_json JSONB NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		// What an ontology says the data means, in a person's words, and what
		// the last audited pass over the files found (ADR-047).
		//
		// On the ontology and not on the dataset: a dataset is a bucket with
		// credentials, and meaning belongs to the layer above it. Beside the
		// manifest rather than inside it, because the manifest is a photograph
		// the next scan replaces and a declaration must not be.
		`ALTER TABLE ontologies ADD COLUMN IF NOT EXISTS card_json JSONB`,
		`ALTER TABLE ontologies ADD COLUMN IF NOT EXISTS structure_scan_json JSONB`,
		// One source, one ontology - as a property of the schema and not only
		// of the code path that creates them.
		//
		// EMSE carried two PREMYOM1000 over one bucket for a month, 31 subjects
		// and 32, with nothing to say which was the live one. The scan path is
		// what closed that, and this is what keeps it closed when somebody adds
		// a second path later - which is the whole argument for a constraint
		// over a check.
		//
		// It could not ship with the guarantee: a failing migration statement
		// stops the backend from starting, and both clusters still carried a
		// duplicate, so the index would have taken the platform down rather
		// than protected it. They were resolved on 2026-10-07, in both cases by
		// deleting the older photograph after moving the live project's link to
		// the newer one. An installation that still carries a duplicate will
		// refuse to start here, loudly, which is the right failure: it names a
		// condition somebody has to decide about rather than guessing which
		// twin to drop.
		`CREATE UNIQUE INDEX IF NOT EXISTS ontologies_one_per_source ON ontologies (source_type, source_id)`,
		`CREATE TABLE IF NOT EXISTS ontology_access (
			ontology_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			subject_type TEXT NOT NULL DEFAULT 'user',
			subject_id TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (ontology_id, subject_type, subject_id)
		)`,
		`UPDATE ontology_access SET subject_id=user_id WHERE subject_id=''`,
		// The paths a scan recognised, kept because an extract is a list of
		// files and has to name the same files a year later. Created after
		// `ontologies` so the foreign key has something to point at - a
		// statement ordered before its own table is a migration that only
		// fails on a fresh database, which is the one nobody runs.
		`CREATE TABLE IF NOT EXISTS ontology_objects (
			ontology_id TEXT NOT NULL REFERENCES ontologies(id) ON DELETE CASCADE,
			path TEXT NOT NULL,
			subject_id TEXT NOT NULL,
			visit TEXT NOT NULL,
			modality TEXT NOT NULL,
			size_bytes BIGINT NOT NULL DEFAULT 0,
			PRIMARY KEY (ontology_id, path)
		)`,
		// Le genre de fichier, a cote des trois axes.
		//
		// Il etait deja calcule au scan et deja liste par modalite dans le
		// manifeste, et nulle part utilisable : prendre les mesures d'une
		// modalite voulait dire prendre la modalite. Sur l'ANTERION de
		// PREMYOM1000 c'est 37 Mo de CSV dans 41 Go d'images, donc il fallait
		// remettre vingt mille images de patients a quelqu'un qui voulait les
		// chiffres. Un ALTER plutot qu'une colonne dans le CREATE : la table
		// existe sur les installations en service, et seule une base vierge
		// verrait le CREATE.
		`ALTER TABLE ontology_objects ADD COLUMN IF NOT EXISTS format TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX IF NOT EXISTS ontology_objects_format_idx ON ontology_objects (ontology_id, format)`,
		// La table de mesure, pour la meme raison que le genre : elle etait
		// deja extraite, listee par modalite, et utilisable nulle part.
		`ALTER TABLE ontology_objects ADD COLUMN IF NOT EXISTS measurement_table TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX IF NOT EXISTS ontology_objects_table_idx ON ontology_objects (ontology_id, measurement_table)`,
		// Le dossier sous la modalite, quand la disposition du dataset en
		// nomme un. C'est l'axe que les deux precedents ne savent pas dire :
		// les surimpressions de segmentation d'ANTERION et les images du
		// visualiseur web enfermees dans l'export DICOM sont toutes des PNG,
		// et seul le dossier les separe.
		`ALTER TABLE ontology_objects ADD COLUMN IF NOT EXISTS data_type TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX IF NOT EXISTS ontology_objects_data_type_idx ON ontology_objects (ontology_id, data_type)`,
		`CREATE INDEX IF NOT EXISTS ontology_objects_subject_idx ON ontology_objects (ontology_id, subject_id)`,
		`CREATE INDEX IF NOT EXISTS ontology_objects_modality_idx ON ontology_objects (ontology_id, modality)`,
		// Every photograph, not only the latest.
		//
		// A rescan replaces the manifest and the previous reading is gone
		// (ADR-043), which is right for the object and wrong for the
		// questions asked afterwards. A subject count that moved from 2 to 31
		// has two possible causes - the study recruiting, or the reading rule
		// changing - and the platform says which at the moment of the rescan;
		// five minutes later nobody can check, because what it compared
		// against no longer exists. An extract is worse off still: it freezes
		// a file list and records the card version it was cut against, while
		// the manifest it was cut from is overwritten the next time anybody
		// presses scan.
		//
		// The manifest is an aggregate, not a file list, so a history is
		// bounded by the shape of the study rather than by its size. The
		// per-file rows stay in ontology_objects, and only the current scan
		// has them.
		//
		// Created after `ontologies`, like the table above and for the same
		// reason.
		`CREATE TABLE IF NOT EXISTS ontology_scans (
			id TEXT PRIMARY KEY,
			ontology_id TEXT NOT NULL REFERENCES ontologies(id) ON DELETE CASCADE,
			manifest_json JSONB NOT NULL,
			generated_by TEXT NOT NULL DEFAULT '',
			generated_at TIMESTAMPTZ NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`,
		`CREATE INDEX IF NOT EXISTS ontology_scans_ontology_idx ON ontology_scans (ontology_id, generated_at DESC)`,
		// The photograph an ontology already holds is its first history entry.
		//
		// Without this the panel is empty on every existing installation until
		// somebody rescans, which reads as a broken feature rather than as "no
		// history was kept before today" - and the current manifest genuinely
		// is a scan that happened, with its own date and author recorded
		// inside it. Only where no history exists, so a second start adds
		// nothing.
		`INSERT INTO ontology_scans (id, ontology_id, manifest_json, generated_by, generated_at, created_at)
		 SELECT gen_random_uuid()::text, o.id, o.manifest_json,
		        COALESCE(o.manifest_json->>'generatedBy', ''),
		        COALESCE((o.manifest_json->>'generatedAt')::timestamptz, o.updated_at),
		        now()
		 FROM ontologies o
		 WHERE NOT EXISTS (SELECT 1 FROM ontology_scans s WHERE s.ontology_id = o.id)`,
		// The rename from "cohort", applied before the tables below are
		// created rather than after.
		//
		// Order is the whole of it. These statements are the schema *and* the
		// migrations, run top to bottom: a rename placed after the CREATE would
		// find an empty "extracts" already made and fail on an installation
		// that had data, while doing nothing visible on a fresh one. That is
		// the shape of bug that only breaks the databases somebody already
		// depends on.
		//
		// Guarded on both sides so it is a no-op twice over: nothing to rename
		// on a fresh install, nothing to do on the second run.
		//
		// The word changed because the object did. A cohort is a group of
		// people; this selects subjects, modalities and visits, and freezes the
		// result. "Extract" says what it is without promising it is made of
		// patients, and carries to domains that have none.
		`DO $$
		BEGIN
			IF to_regclass('public.cohorts') IS NOT NULL
			   AND to_regclass('public.extracts') IS NULL THEN
				ALTER TABLE cohorts RENAME TO extracts;
			END IF;
			IF to_regclass('public.cohort_members') IS NOT NULL
			   AND to_regclass('public.extract_members') IS NULL THEN
				ALTER TABLE cohort_members RENAME TO extract_members;
			END IF;
			IF to_regclass('public.extract_members') IS NOT NULL
			   AND EXISTS (SELECT 1 FROM information_schema.columns
			               WHERE table_name = 'extract_members' AND column_name = 'cohort_id') THEN
				ALTER TABLE extract_members RENAME COLUMN cohort_id TO extract_id;
			END IF;
		END $$;`,
		// An extract is frozen when it is declared: the filter is kept for the
		// record, and the resolved file list is what a mount and a rerun use.
		// An extract that silently followed its source would make last month's n
		// unreproducible.
		`CREATE TABLE IF NOT EXISTS extracts (
			id TEXT PRIMARY KEY,
			ontology_id TEXT NOT NULL REFERENCES ontologies(id) ON DELETE CASCADE,
			project_id TEXT NOT NULL,
			owner_user_id TEXT NOT NULL,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			subjects_json JSONB NOT NULL DEFAULT '[]',
			modalities_json JSONB NOT NULL DEFAULT '[]',
			visits_json JSONB NOT NULL DEFAULT '[]',
			object_count INTEGER NOT NULL DEFAULT 0,
			total_bytes BIGINT NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		// Le genre de fichier retenu, a cote des trois axes de selection.
		// ALTER et non colonne du CREATE : la table existe deja partout.
		`ALTER TABLE extracts ADD COLUMN IF NOT EXISTS formats_json JSONB NOT NULL DEFAULT '[]'`,
		`ALTER TABLE extracts ADD COLUMN IF NOT EXISTS tables_json JSONB NOT NULL DEFAULT '[]'`,
		// Les dossiers sous la modalite retenus par l'extrait. Comme les deux
		// precedents : la selection est ce que quelqu'un relit un an apres
		// pour savoir ce qui a ete communique.
		`ALTER TABLE extracts ADD COLUMN IF NOT EXISTS data_types_json JSONB NOT NULL DEFAULT '[]'`,
		// Les lectures accordees sur un extrait.
		//
		// Un extrait n'etait visible que par qui voyait l'ontologie : donner
		// une selection a un partenaire voulait dire lui donner l'etude, ou
		// lui transferer l'extrait et le perdre. Meme forme que
		// dataset_access, parce que c'est la meme question.
		`CREATE TABLE IF NOT EXISTS extract_access (
			extract_id TEXT NOT NULL REFERENCES extracts(id) ON DELETE CASCADE,
			subject_type TEXT NOT NULL,
			subject_id TEXT NOT NULL,
			role TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (extract_id, subject_type, subject_id)
		)`,
		`CREATE TABLE IF NOT EXISTS extract_members (
			extract_id TEXT NOT NULL REFERENCES extracts(id) ON DELETE CASCADE,
			path TEXT NOT NULL,
			subject_id TEXT NOT NULL,
			visit TEXT NOT NULL,
			modality TEXT NOT NULL,
			size_bytes BIGINT NOT NULL DEFAULT 0,
			PRIMARY KEY (extract_id, path)
		)`,
		`CREATE INDEX IF NOT EXISTS extracts_project_idx ON extracts (project_id)`,
		// La propriete transferable, comme sur un dataset ou une ontologie.
		//
		// Le defaut remplit la colonne pour les lignes existantes, puis
		// l UPDATE leur donne leur auteur : un extrait declare avant ce jour
		// appartient a la personne qui l a declare, ce qui est ce qui etait
		// vrai sans que la base sache le dire.
		// Le dernier objet du catalogue a ne pas etre transferable.
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS owner_type TEXT NOT NULL DEFAULT 'user'`,
		`ALTER TABLE datasources ADD COLUMN IF NOT EXISTS owner_id TEXT NOT NULL DEFAULT ''`,
		`UPDATE datasources SET owner_id=owner_user_id WHERE owner_id=''`,
		`ALTER TABLE extracts ADD COLUMN IF NOT EXISTS owner_type TEXT NOT NULL DEFAULT 'user'`,
		`ALTER TABLE extracts ADD COLUMN IF NOT EXISTS owner_id TEXT NOT NULL DEFAULT ''`,
		// La disposition : l'ordre des niveaux que le montage construit.
		//
		// Vide pour tout ce qui existe deja, ce qui veut dire la disposition
		// par defaut - sujet d'abord, celle que l'arbre codait en dur. Un
		// extrait declare avant ce jour ne bouge donc pas.
		`ALTER TABLE extracts ADD COLUMN IF NOT EXISTS layout_json JSONB NOT NULL DEFAULT '[]'`,
		`UPDATE extracts SET owner_id=owner_user_id WHERE owner_id=''`,

		// Un extrait se rattache comme tout ce qui est au-dessus de lui.
		//
		// Il portait un project_id decide a sa declaration et jamais ensuite -
		// le meme prealable que l ontologie a abandonne, une couche plus bas.
		// La reprise ci-dessous conserve les rattachements existants : un
		// extrait declare dans un projet y reste monte, ce qui est ce qui
		// etait vrai avant que la base sache l exprimer autrement.
		`CREATE TABLE IF NOT EXISTS project_extract_links (
			project_id TEXT NOT NULL,
			extract_id TEXT NOT NULL REFERENCES extracts(id) ON DELETE CASCADE,
			created_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (project_id, extract_id)
		)`,
		// Le projet que chaque extrait nommait devient sa premiere ligne de
		// lien, sauf quand ce projet n'existe plus.
		//
		// Sans ce test, la reprise recopiait des project_id de projets
		// supprimes : deux lignes sont arrivees ainsi sur EMSE, invisibles
		// dans l'interface et signalees par le controle d'orphelins le jour
		// meme. Un extrait dont le projet a disparu n'est rattache a rien,
		// ce qui est exactement vrai - et il reste rattachable, puisque le
		// rattachement est devenu un lien.
		`INSERT INTO project_extract_links (project_id, extract_id, created_at)
			SELECT e.project_id, e.id, e.created_at FROM extracts e
			WHERE COALESCE(e.project_id, '') <> ''
			  AND EXISTS (SELECT 1 FROM projects p WHERE p.id = e.project_id)
			ON CONFLICT (project_id, extract_id) DO NOTHING`,
		`CREATE TABLE IF NOT EXISTS project_ontology_links (
			project_id TEXT NOT NULL,
			ontology_id TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (project_id, ontology_id)
		)`,
		`CREATE TABLE IF NOT EXISTS user_preferences (
			user_id TEXT NOT NULL,
			key TEXT NOT NULL,
			value TEXT NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (user_id, key)
		)`,
		`CREATE TABLE IF NOT EXISTS platform_settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			updated_by TEXT NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS rbac_policy (
			id TEXT PRIMARY KEY,
			policy_json JSONB NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS storage_endpoints (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			provider TEXT NOT NULL,
			endpoint_url TEXT NOT NULL,
			region TEXT NOT NULL DEFAULT '',
			classification TEXT NOT NULL DEFAULT 'internal',
			purpose TEXT NOT NULL DEFAULT 'general',
			use_ssl BOOLEAN NOT NULL DEFAULT TRUE,
			default_backup BOOLEAN NOT NULL DEFAULT FALSE,
			default_dataset BOOLEAN NOT NULL DEFAULT FALSE,
			secret_name TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'unchecked',
			status_message TEXT NOT NULL DEFAULT '',
			last_checked_at TIMESTAMPTZ NULL,
			created_by TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_storage_endpoints_purpose ON storage_endpoints (purpose)`,
		`CREATE INDEX IF NOT EXISTS idx_storage_endpoints_classification ON storage_endpoints (classification)`,
		// Le vocabulaire de l'installation pour la sensibilite de ses donnees
		// (ADR-061). Une seule propriete est appliquee - `regulated` - et
		// l'etiquette est le mot du client.
		//
		// Pas de suppression : un niveau deja utilise nomme des datasets, des
		// manifestes d'instantane et des lignes d'audit. Le retirer laisserait
		// ces lignes pointer sur un mot que personne ne resout, et l'ecran ne
		// saurait plus dire pourquoi un montage est passe en lecture seule.
		`CREATE TABLE IF NOT EXISTS data_classifications (
			key TEXT PRIMARY KEY,
			label TEXT NOT NULL,
			regulated BOOLEAN NOT NULL DEFAULT FALSE,
			description TEXT NOT NULL DEFAULT '',
			position INT NOT NULL DEFAULT 50
		)`,
		// "non-hds" voulait dire "aucune regle". Il devient "standard" : le
		// mot ne doit pas sonner protege, puisque c'est exactement la
		// categorie que la regle de co-montage passe en lecture seule.
		`UPDATE datasets SET classification='standard' WHERE classification='non-hds'`,
		`ALTER TABLE datasets ALTER COLUMN classification SET DEFAULT 'standard'`,
		`CREATE TABLE IF NOT EXISTS platform_health_events (
			id TEXT PRIMARY KEY,
			key TEXT NOT NULL,
			source TEXT NOT NULL,
			severity TEXT NOT NULL,
			summary TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '',
			raised_at TIMESTAMPTZ NOT NULL,
			resolved_at TIMESTAMPTZ
		)`,
		// One open row per condition. The watcher forgets what it announced
		// when the process restarts and re-raises on its first sweep, so
		// without this every deployment would fork a second interval and the
		// history would claim the platform recovered and relapsed each time.
		`CREATE UNIQUE INDEX IF NOT EXISTS platform_health_events_open_key
			ON platform_health_events (key) WHERE resolved_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS platform_health_events_raised_at
			ON platform_health_events (raised_at DESC)`,
		// The project surface's conversations (ADR-062).
		//
		// Kept rather than held in a process: a conversation is a project
		// asset, and a surface people work in every day cannot lose their
		// threads on a restart. What makes that defensible is the deletion
		// beside it - by the person, and with the project.
		`CREATE TABLE IF NOT EXISTS assistant_conversations (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			title TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			turns INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS assistant_conversations_scope
			ON assistant_conversations (user_id, project_id, updated_at DESC)`,
		`CREATE TABLE IF NOT EXISTS assistant_messages (
			id TEXT PRIMARY KEY,
			conversation_id TEXT NOT NULL,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS assistant_messages_thread
			ON assistant_messages (conversation_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS agents (
			id TEXT PRIMARY KEY,
			owner_user_id TEXT NOT NULL,
			project_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL,
			mission TEXT NOT NULL,
			schedule TEXT NOT NULL,
			actions_json TEXT NOT NULL DEFAULT '[]',
			enabled BOOLEAN NOT NULL DEFAULT TRUE,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			last_run_at TIMESTAMPTZ,
			last_report TEXT NOT NULL DEFAULT '',
			last_quiet BOOLEAN NOT NULL DEFAULT FALSE
		)`,
		`CREATE TABLE IF NOT EXISTS agent_teams (
			id TEXT PRIMARY KEY,
			owner_user_id TEXT NOT NULL,
			project_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL,
			purpose TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		// Added rather than recreated: the rows that exist carry neither, and
		// the domain derives a role from the actions when the column is empty
		// - a derivation that is stated beats a migration that guesses.
		`ALTER TABLE agents ADD COLUMN IF NOT EXISTS team_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE agents ADD COLUMN IF NOT EXISTS role TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX IF NOT EXISTS idx_agents_team ON agents (team_id)`,
		// What a job read. Added rather than backfilled: the runs that already
		// happened cannot be reconstructed, and pretending otherwise would be
		// worse than an empty list that says so.
		`ALTER TABLE jobs ADD COLUMN IF NOT EXISTS datasets_json TEXT NOT NULL DEFAULT '[]'`,
		`CREATE TABLE IF NOT EXISTS agent_mandates (
			id TEXT PRIMARY KEY,
			team_id TEXT NOT NULL,
			lead_id TEXT NOT NULL,
			member_id TEXT NOT NULL,
			action TEXT NOT NULL,
			granted_by_user_id TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			UNIQUE (lead_id, member_id, action)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_mandates_team ON agent_mandates (team_id)`,
		`CREATE TABLE IF NOT EXISTS agent_runs (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			report TEXT NOT NULL DEFAULT '',
			quiet BOOLEAN NOT NULL DEFAULT FALSE,
			actions_json TEXT NOT NULL DEFAULT '[]',
			error TEXT NOT NULL DEFAULT '',
			started_at TIMESTAMPTZ NOT NULL,
			finished_at TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS agent_runs_by_agent ON agent_runs (agent_id, started_at DESC)`,
		// After the table, which is the whole point: this ALTER sat above the
		// CREATE and every installation that already had the table ran it
		// happily, so nothing showed. A fresh database refused to start - the
		// column cannot be added to a table that does not exist yet - and only
		// a first install would ever have found out.
		`ALTER TABLE agent_runs ADD COLUMN IF NOT EXISTS question TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS backup_runs (
			id TEXT PRIMARY KEY,
			status TEXT NOT NULL,
			created_by TEXT NOT NULL,
			bucket TEXT NOT NULL,
			prefix TEXT NOT NULL,
			object_key TEXT NOT NULL DEFAULT '',
			report_json JSONB NOT NULL DEFAULT '{}',
			error TEXT NOT NULL DEFAULT '',
			started_at TIMESTAMPTZ NOT NULL,
			ended_at TIMESTAMPTZ
		)`,
		// A team is a group of people inside an organization, and the unit
		// work is actually organised in. The two things the platform could
		// already name do not cover it: an organization is an identity fact
		// held in the directory, and a person is a grant made one project at
		// a time.
		//
		// The organization is stored as the directory gave it. No foreign key
		// can be written against a table that does not exist here, and the
		// platform must not pretend to own an identifier it cannot enforce.
		// Qui administre ce qu'une organisation possede.
		//
		// Vide a l'installation, et c'est voulu : tant qu'une organisation
		// n'a nomme personne, ce qu'elle possede n'est administre que par un
		// administrateur de la plateforme. L'inverse - deduire le droit de
		// l'appartenance - est exactement ce qui donnait a tout nouveau venu
		// le pouvoir d'effacer un bucket de sante le jour de son arrivee.
		// Ce qu'un role peut creer (ADR-049). Les trois lignes fournies ne
		// sont pas ici : elles viennent du code, et c'est ce qui les rend
		// non modifiables. Seules les lignes de l'installation sont stockees.
		`CREATE TABLE IF NOT EXISTS platform_roles (
			key TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			capabilities_json JSONB NOT NULL DEFAULT '[]',
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS platform_role_overrides (
			role_key TEXT PRIMARY KEY,
			added_json JSONB NOT NULL DEFAULT '[]',
			removed_json JSONB NOT NULL DEFAULT '[]',
			updated_at TIMESTAMPTZ NOT NULL,
			updated_by TEXT NOT NULL DEFAULT ''
		)`,
		// La ligne que chaque personne porte. Absente veut dire
		// « utilisateur », ce qui est la lecture sure et ce que tout compte
		// faisait deja.
		`CREATE TABLE IF NOT EXISTS user_platform_roles (
			user_id TEXT PRIMARY KEY,
			role_key TEXT NOT NULL,
			assigned_by TEXT NOT NULL DEFAULT '',
			assigned_at TIMESTAMPTZ NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS organization_policies (
			organization_id TEXT PRIMARY KEY,
			membership_grant TEXT NOT NULL DEFAULT 'none',
			updated_at TIMESTAMPTZ NOT NULL,
			updated_by TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS organization_admins (
			organization_id TEXT NOT NULL,
			subject_type TEXT NOT NULL,
			subject_id TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (organization_id, subject_type, subject_id)
		)`,
		`CREATE TABLE IF NOT EXISTS teams (
			id TEXT PRIMARY KEY,
			organization_id TEXT NOT NULL,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		// Unique within the organization, not globally: two customers may each
		// have a "Data Science", and forcing them to differ would leak one
		// installation's tenants to another. Lowered so a second team cannot
		// be created by changing the case of the first.
		`CREATE UNIQUE INDEX IF NOT EXISTS teams_org_name_unique
			ON teams (organization_id, lower(name))`,
		// Membership. The moment of joining is kept because a grant reaching
		// somebody through a team is answerable like any other: an auditor
		// asking why this person read that dataset in March needs to know they
		// were in the team in March.
		`CREATE TABLE IF NOT EXISTS team_members (
			team_id TEXT NOT NULL,
			user_id TEXT NOT NULL,
			joined_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (team_id, user_id)
		)`,
		// Asked in both directions: the team screen lists its people, and a
		// person's effective role needs every team they belong to.
		`CREATE INDEX IF NOT EXISTS team_members_user
			ON team_members (user_id)`,
		// The third way a role reaches a project, beside the person and the
		// organization. Deliberately the same shape as the other two, so the
		// resolution stays one comparison of three grants rather than a
		// special case.
		`CREATE TABLE IF NOT EXISTS access_team_roles (
			project_id TEXT NOT NULL,
			team_id TEXT NOT NULL,
			role TEXT NOT NULL,
			PRIMARY KEY (project_id, team_id)
		)`,
		`CREATE INDEX IF NOT EXISTS access_team_roles_team
			ON access_team_roles (team_id)`,
		// Workflows (ADR-046): what runs when an agent works. Steps and step
		// runs are JSON on their row, because neither is ever read apart from
		// its parent and a run is persisted whole after every step.
		`CREATE TABLE IF NOT EXISTS workflows (
			id TEXT PRIMARY KEY,
			owner_user_id TEXT NOT NULL,
			project_id TEXT NOT NULL,
			name TEXT NOT NULL,
			schedule TEXT NOT NULL DEFAULT 'manual',
			steps_json TEXT NOT NULL DEFAULT '[]',
			enabled BOOLEAN NOT NULL DEFAULT TRUE,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			last_run_at TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS workflows_by_owner ON workflows (owner_user_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS workflow_runs (
			id TEXT PRIMARY KEY,
			workflow_id TEXT NOT NULL,
			status TEXT NOT NULL,
			steps_json TEXT NOT NULL DEFAULT '[]',
			error TEXT NOT NULL DEFAULT '',
			started_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL,
			finished_at TIMESTAMPTZ
		)`,
		`CREATE INDEX IF NOT EXISTS workflow_runs_by_workflow ON workflow_runs (workflow_id, started_at DESC)`,
		// The scheduler's question, every five minutes: what is unfinished.
		`CREATE INDEX IF NOT EXISTS workflow_runs_unfinished ON workflow_runs (status, started_at)`,
		// What somebody uploaded to say they were trained to handle
		// confidential data. The document itself is in object storage; this
		// row is what the platform knows about it.
		//
		// A history rather than one row per person: a re-certification is a
		// new document, and replacing the old one would lose the answer to
		// "were they covered in March", which is the question an audit asks.
		`CREATE TABLE IF NOT EXISTS training_attestations (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			subject TEXT NOT NULL DEFAULT '',
			file_name TEXT NOT NULL,
			content_type TEXT NOT NULL DEFAULT 'application/pdf',
			size BIGINT NOT NULL DEFAULT 0,
			storage_key TEXT NOT NULL,
			valid_until TIMESTAMPTZ NULL,
			uploaded_at TIMESTAMPTZ NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS training_attestations_by_user
			ON training_attestations (user_id, uploaded_at DESC)`,
	}
}

func (s *Store) migrate(ctx context.Context) error {
	stmts := migrationStatements()
	for _, stmt := range stmts {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE projects p
		SET owner_type='user',
			owner_id=(SELECT a.user_id FROM access_roles a WHERE a.project_id=p.id AND a.role='admin' ORDER BY a.user_id LIMIT 1)
		WHERE p.owner_id='' AND EXISTS (SELECT 1 FROM access_roles a WHERE a.project_id=p.id AND a.role='admin')`); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE user_secrets ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ NULL`); err != nil {
		return err
	}
	// Le vocabulaire livre, sur une installation qui n'en a aucun. Pas un
	// upsert : un administrateur qui a renomme un niveau ou en a retire un ne
	// doit pas retrouver son choix defait au redemarrage suivant.
	if err := s.SeedClassifications(); err != nil {
		return err
	}
	return nil
}

func (s *Store) List() ([]project.Project, error) {
	rows, err := s.db.Query(`SELECT id, name, description, owner_type, owner_id, workspace_storage_size, created_at, updated_at FROM projects ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []project.Project{}
	for rows.Next() {
		var p project.Project
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.OwnerType, &p.OwnerID, &p.WorkspaceStorageSize, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) Create(p project.Project) error {
	_, err := s.db.Exec(`INSERT INTO projects (id, name, description, owner_type, owner_id, workspace_storage_size, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, p.ID, p.Name, p.Description, p.OwnerType, p.OwnerID, p.WorkspaceStorageSize, p.CreatedAt, p.UpdatedAt)
	return err
}

func (s *Store) UpdateProjectMetadata(projectID, name, description string) error {
	_, err := s.db.Exec(`UPDATE projects SET name=$2, description=$3, updated_at=NOW() WHERE id=$1`, strings.TrimSpace(projectID), strings.TrimSpace(name), strings.TrimSpace(description))
	return err
}

func (s *Store) UpdateProjectWorkspaceStorageSize(projectID, size string) error {
	_, err := s.db.Exec(`UPDATE projects SET workspace_storage_size=$2, updated_at=NOW() WHERE id=$1`, strings.TrimSpace(projectID), strings.TrimSpace(size))
	return err
}

func (s *Store) ListHardwareTiers() ([]hardware.Tier, error) {
	rows, err := s.db.Query(`SELECT id, name, description, cpu_request, cpu_limit, memory_request, memory_limit, ephemeral_request, ephemeral_limit, is_default, position FROM hardware_tiers ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []hardware.Tier{}
	for rows.Next() {
		var tier hardware.Tier
		if err := rows.Scan(&tier.ID, &tier.Name, &tier.Description, &tier.CPURequest, &tier.CPULimit, &tier.MemoryRequest, &tier.MemoryLimit, &tier.EphemeralStorageRequest, &tier.EphemeralStorageLimit, &tier.Default, &tier.Position); err != nil {
			return nil, err
		}
		out = append(out, tier)
	}
	return out, rows.Err()
}

func (s *Store) UpsertHardwareTier(tier hardware.Tier) error {
	// Clearing the other defaults first: the partial unique index refuses a
	// second default outright, so the write would fail rather than silently
	// leave two.
	if tier.Default {
		if _, err := s.db.Exec(`UPDATE hardware_tiers SET is_default=FALSE WHERE id<>$1`, tier.ID); err != nil {
			return err
		}
	}
	_, err := s.db.Exec(`INSERT INTO hardware_tiers (id, name, description, cpu_request, cpu_limit, memory_request, memory_limit, ephemeral_request, ephemeral_limit, is_default, position)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, description=EXCLUDED.description, cpu_request=EXCLUDED.cpu_request, cpu_limit=EXCLUDED.cpu_limit,
			memory_request=EXCLUDED.memory_request, memory_limit=EXCLUDED.memory_limit, ephemeral_request=EXCLUDED.ephemeral_request,
			ephemeral_limit=EXCLUDED.ephemeral_limit, is_default=EXCLUDED.is_default, position=EXCLUDED.position`,
		tier.ID, tier.Name, tier.Description, tier.CPURequest, tier.CPULimit, tier.MemoryRequest, tier.MemoryLimit, tier.EphemeralStorageRequest, tier.EphemeralStorageLimit, tier.Default, tier.Position)
	return err
}

func (s *Store) DeleteHardwareTier(id string) error {
	_, err := s.db.Exec(`DELETE FROM hardware_tiers WHERE id=$1`, strings.TrimSpace(id))
	return err
}

func (s *Store) GetProjectQuota(projectID string) (quota.Quota, bool, error) {
	row := s.db.QueryRow(`SELECT project_id, max_vcpu, max_memory_gib, max_workspaces, max_jobs FROM project_quotas WHERE project_id=$1`, strings.TrimSpace(projectID))
	var item quota.Quota
	if err := row.Scan(&item.ProjectID, &item.MaxVCPU, &item.MaxMemoryGiB, &item.MaxWorkspaces, &item.MaxJobs); err != nil {
		if err == sql.ErrNoRows {
			return quota.Quota{}, false, nil
		}
		return quota.Quota{}, false, err
	}
	return item, true, nil
}

func (s *Store) ListProjectQuotas() ([]quota.Quota, error) {
	rows, err := s.db.Query(`SELECT project_id, max_vcpu, max_memory_gib, max_workspaces, max_jobs FROM project_quotas ORDER BY project_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []quota.Quota{}
	for rows.Next() {
		var item quota.Quota
		if err := rows.Scan(&item.ProjectID, &item.MaxVCPU, &item.MaxMemoryGiB, &item.MaxWorkspaces, &item.MaxJobs); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) SetProjectQuota(item quota.Quota) error {
	if item.Empty() {
		return s.DeleteProjectQuota(item.ProjectID)
	}
	_, err := s.db.Exec(`INSERT INTO project_quotas (project_id, max_vcpu, max_memory_gib, max_workspaces, max_jobs, updated_at)
		VALUES ($1,$2,$3,$4,$5,NOW())
		ON CONFLICT (project_id) DO UPDATE SET max_vcpu=EXCLUDED.max_vcpu, max_memory_gib=EXCLUDED.max_memory_gib,
			max_workspaces=EXCLUDED.max_workspaces, max_jobs=EXCLUDED.max_jobs, updated_at=NOW()`,
		strings.TrimSpace(item.ProjectID), item.MaxVCPU, item.MaxMemoryGiB, item.MaxWorkspaces, item.MaxJobs)
	return err
}

func (s *Store) DeleteProjectQuota(projectID string) error {
	_, err := s.db.Exec(`DELETE FROM project_quotas WHERE project_id=$1`, strings.TrimSpace(projectID))
	return err
}

func (s *Store) RecordUsageSamples(samples []usage.Sample) error {
	if len(samples) == 0 {
		return nil
	}
	transaction, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = transaction.Rollback() }()
	statement, err := transaction.Prepare(`INSERT INTO usage_samples (project_id, at, vcpu, memory_gib, workspaces, jobs, apps)
		VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (project_id, at) DO NOTHING`)
	if err != nil {
		return err
	}
	defer statement.Close()
	for _, sample := range samples {
		if _, err := statement.Exec(sample.ProjectID, sample.At.UTC(), sample.VCPU, sample.MemoryGiB, sample.Workspaces, sample.Jobs, sample.Apps); err != nil {
			return err
		}
	}
	return transaction.Commit()
}

func (s *Store) ListUsageSamplesByProject(projectID string, from, to time.Time) ([]usage.Sample, error) {
	rows, err := s.db.Query(`SELECT project_id, at, vcpu, memory_gib, workspaces, jobs, apps
		FROM usage_samples WHERE project_id=$1 AND at >= $2 AND at <= $3 ORDER BY at`,
		strings.TrimSpace(projectID), from.UTC(), to.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []usage.Sample{}
	for rows.Next() {
		var sample usage.Sample
		if err := rows.Scan(&sample.ProjectID, &sample.At, &sample.VCPU, &sample.MemoryGiB, &sample.Workspaces, &sample.Jobs, &sample.Apps); err != nil {
			return nil, err
		}
		out = append(out, sample)
	}
	return out, rows.Err()
}

func (s *Store) ListUsageProjects(from, to time.Time) ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT project_id FROM usage_samples WHERE at >= $1 AND at <= $2 ORDER BY project_id`, from.UTC(), to.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) DeleteUsageSamplesBefore(cutoff time.Time) (int64, error) {
	result, err := s.db.Exec(`DELETE FROM usage_samples WHERE at < $1`, cutoff.UTC())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *Store) UpdateProjectOwner(projectID, ownerType, ownerID string) error {
	_, err := s.db.Exec(`UPDATE projects SET owner_type=$2, owner_id=$3, updated_at=NOW() WHERE id=$1`, strings.TrimSpace(projectID), strings.TrimSpace(ownerType), strings.TrimSpace(ownerID))
	return err
}

func (s *Store) DeleteProject(projectID string) error {
	pid := strings.TrimSpace(projectID)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`DELETE FROM access_roles WHERE project_id=$1`,
		`DELETE FROM project_datasets WHERE project_id=$1`,
		`DELETE FROM project_repositories WHERE project_id=$1`,
		`DELETE FROM project_datasources WHERE project_id=$1`,
		`DELETE FROM workspaces WHERE project_id=$1`,
		`DELETE FROM builds WHERE project_id=$1`,
		`DELETE FROM apps WHERE project_id=$1`,
		`DELETE FROM jobs WHERE project_id=$1`,
		`DELETE FROM pods WHERE project_id=$1`,
		// A token scoped to the project goes with it. Without this line it
		// survives, and the nightly check finds a credential pointing at an
		// identifier nothing resolves - which is how it was found. A revoked
		// one is only litter; a live one is a credential nobody can see on
		// any screen, because every screen lists tokens through the project.
		`DELETE FROM api_tokens WHERE project_id=$1`,
		`DELETE FROM projects WHERE id=$1`,
	}
	for _, stmt := range statements {
		if _, err := tx.Exec(stmt, pid); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (s *Store) SetRole(projectID, userID string, role access.Role) {
	_, err := s.db.Exec(`
		INSERT INTO access_roles (project_id, user_id, role) VALUES ($1,$2,$3)
		ON CONFLICT (project_id, user_id) DO UPDATE SET role = EXCLUDED.role
	`, strings.TrimSpace(projectID), strings.TrimSpace(userID), string(role))
	if err != nil {
		log.Printf("warning: failed to persist access role: %v", err)
	}
}

func (s *Store) RemoveRole(projectID, userID string) {
	_, err := s.db.Exec(`DELETE FROM access_roles WHERE project_id=$1 AND user_id=$2`,
		strings.TrimSpace(projectID), strings.TrimSpace(userID))
	if err != nil {
		log.Printf("warning: failed to remove access role: %v", err)
	}
}

func (s *Store) GetRole(projectID, userID string) (access.Role, bool) {
	var role string
	err := s.db.QueryRow(`SELECT role FROM access_roles WHERE project_id=$1 AND user_id=$2`, strings.TrimSpace(projectID), strings.TrimSpace(userID)).Scan(&role)
	if err == sql.ErrNoRows {
		return "", false
	}
	if err != nil {
		log.Printf("warning: failed to read access role: %v", err)
		return "", false
	}
	return access.Role(role), true
}

func (s *Store) ListProjectRoles() ([]storepkg.ProjectRole, error) {
	rows, err := s.db.Query(`SELECT project_id, user_id, role FROM access_roles ORDER BY project_id, user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []storepkg.ProjectRole{}
	for rows.Next() {
		var item storepkg.ProjectRole
		var role string
		if err := rows.Scan(&item.ProjectID, &item.UserID, &role); err != nil {
			return nil, err
		}
		item.Role = access.Role(role)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ListBuilds() ([]build.Build, error) {
	rows, err := s.db.Query(`SELECT id, project_id, git_repository, git_ref, dockerfile_path, dockerfile_content, context_path, destination_image, job_name, status, created_at, name, commit_sha, image_digest, failure_reason FROM builds ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []build.Build{}
	for rows.Next() {
		var b build.Build
		if err := rows.Scan(&b.ID, &b.ProjectID, &b.GitRepository, &b.GitRef, &b.DockerfilePath, &b.DockerfileContent, &b.ContextPath, &b.DestinationImage, &b.JobName, &b.Status, &b.CreatedAt, &b.Name, &b.CommitSHA, &b.ImageDigest, &b.FailureReason); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) ListApps() ([]app.App, error) {
	rows, err := s.db.Query(`SELECT id, project_id, owner_user_id, owner_type, owner_id, kind, name, slug, image, command_json, args_json, port, pod_name, service_name, status, access_url, access_mode, allowed_users_json, allowed_organizations_json, created_at, published, active_revision, published_at, hardware_tier FROM apps ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []app.App{}
	for rows.Next() {
		var item app.App
		var commandJSON, argsJSON, usersJSON, organizationsJSON []byte
		if err := rows.Scan(&item.ID, &item.ProjectID, &item.OwnerUserID, &item.OwnerType, &item.OwnerID, &item.Kind, &item.Name, &item.Slug, &item.Image, &commandJSON, &argsJSON, &item.Port, &item.PodName, &item.ServiceName, &item.Status, &item.AccessURL, &item.AccessMode, &usersJSON, &organizationsJSON, &item.CreatedAt, &item.Published, &item.ActiveRevision, &item.PublishedAt, &item.HardwareTier); err != nil {
			return nil, err
		}
		if len(commandJSON) > 0 {
			_ = json.Unmarshal(commandJSON, &item.Command)
		}
		if len(argsJSON) > 0 {
			_ = json.Unmarshal(argsJSON, &item.Args)
		}
		_ = json.Unmarshal(usersJSON, &item.AllowedUsers)
		_ = json.Unmarshal(organizationsJSON, &item.AllowedOrganizations)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetAppByID(id string) (app.App, bool, error) {
	var item app.App
	var commandJSON, argsJSON, usersJSON, organizationsJSON []byte
	err := s.db.QueryRow(`SELECT id, project_id, owner_user_id, owner_type, owner_id, kind, name, slug, image, command_json, args_json, port, pod_name, service_name, status, access_url, access_mode, allowed_users_json, allowed_organizations_json, created_at, published, active_revision, published_at, hardware_tier FROM apps WHERE id=$1`, strings.TrimSpace(id)).Scan(
		&item.ID,
		&item.ProjectID,
		&item.OwnerUserID,
		&item.OwnerType,
		&item.OwnerID,
		&item.Kind,
		&item.Name,
		&item.Slug,
		&item.Image,
		&commandJSON,
		&argsJSON,
		&item.Port,
		&item.PodName,
		&item.ServiceName,
		&item.Status,
		&item.AccessURL,
		&item.AccessMode,
		&usersJSON,
		&organizationsJSON,
		&item.CreatedAt,
		&item.Published,
		&item.ActiveRevision,
		&item.PublishedAt,
		&item.HardwareTier,
	)
	if err == sql.ErrNoRows {
		return app.App{}, false, nil
	}
	if err != nil {
		return app.App{}, false, err
	}
	if len(commandJSON) > 0 {
		_ = json.Unmarshal(commandJSON, &item.Command)
	}
	if len(argsJSON) > 0 {
		_ = json.Unmarshal(argsJSON, &item.Args)
	}
	_ = json.Unmarshal(usersJSON, &item.AllowedUsers)
	_ = json.Unmarshal(organizationsJSON, &item.AllowedOrganizations)
	return item, true, nil
}

func (s *Store) GetAppBySlug(slug string) (app.App, bool, error) {
	var item app.App
	var commandJSON, argsJSON, usersJSON, organizationsJSON []byte
	err := s.db.QueryRow(`SELECT id, project_id, owner_user_id, owner_type, owner_id, kind, name, slug, image, command_json, args_json, port, pod_name, service_name, status, access_url, access_mode, allowed_users_json, allowed_organizations_json, created_at, published, active_revision, published_at, hardware_tier FROM apps WHERE slug=$1`, strings.TrimSpace(strings.ToLower(slug))).Scan(
		&item.ID,
		&item.ProjectID,
		&item.OwnerUserID,
		&item.OwnerType,
		&item.OwnerID,
		&item.Kind,
		&item.Name,
		&item.Slug,
		&item.Image,
		&commandJSON,
		&argsJSON,
		&item.Port,
		&item.PodName,
		&item.ServiceName,
		&item.Status,
		&item.AccessURL,
		&item.AccessMode,
		&usersJSON,
		&organizationsJSON,
		&item.CreatedAt,
		&item.Published,
		&item.ActiveRevision,
		&item.PublishedAt,
		&item.HardwareTier,
	)
	if err == sql.ErrNoRows {
		return app.App{}, false, nil
	}
	if err != nil {
		return app.App{}, false, err
	}
	if len(commandJSON) > 0 {
		_ = json.Unmarshal(commandJSON, &item.Command)
	}
	if len(argsJSON) > 0 {
		_ = json.Unmarshal(argsJSON, &item.Args)
	}
	_ = json.Unmarshal(usersJSON, &item.AllowedUsers)
	_ = json.Unmarshal(organizationsJSON, &item.AllowedOrganizations)
	return item, true, nil
}

func (s *Store) CreateApp(item app.App) error {
	commandJSON, _ := json.Marshal(item.Command)
	argsJSON, _ := json.Marshal(item.Args)
	usersJSON, _ := json.Marshal(item.AllowedUsers)
	organizationsJSON, _ := json.Marshal(item.AllowedOrganizations)
	_, err := s.db.Exec(`INSERT INTO apps (id, project_id, owner_user_id, owner_type, owner_id, kind, name, slug, image, command_json, args_json, port, pod_name, service_name, status, access_url, access_mode, allowed_users_json, allowed_organizations_json, created_at, hardware_tier) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`,
		item.ID,
		item.ProjectID,
		item.OwnerUserID,
		item.OwnerType,
		item.OwnerID,
		item.Kind,
		item.Name,
		item.Slug,
		item.Image,
		commandJSON,
		argsJSON,
		item.Port,
		item.PodName,
		item.ServiceName,
		item.Status,
		item.AccessURL,
		item.AccessMode,
		usersJSON,
		organizationsJSON,
		item.CreatedAt,
		item.HardwareTier,
	)
	return err
}

func (s *Store) UpsertApp(item app.App) error {
	commandJSON, _ := json.Marshal(item.Command)
	argsJSON, _ := json.Marshal(item.Args)
	usersJSON, _ := json.Marshal(item.AllowedUsers)
	organizationsJSON, _ := json.Marshal(item.AllowedOrganizations)
	_, err := s.db.Exec(`
		INSERT INTO apps (id, project_id, owner_user_id, owner_type, owner_id, kind, name, slug, image, command_json, args_json, port, pod_name, service_name, status, access_url, access_mode, allowed_users_json, allowed_organizations_json, created_at, published, active_revision, published_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)
		ON CONFLICT (id) DO UPDATE SET
			project_id=EXCLUDED.project_id,
			owner_type=EXCLUDED.owner_type,
			owner_id=EXCLUDED.owner_id,
			kind=EXCLUDED.kind,
			name=EXCLUDED.name,
			slug=EXCLUDED.slug,
			image=EXCLUDED.image,
			command_json=EXCLUDED.command_json,
			args_json=EXCLUDED.args_json,
			port=EXCLUDED.port,
			pod_name=EXCLUDED.pod_name,
			service_name=EXCLUDED.service_name,
			status=EXCLUDED.status,
			access_url=EXCLUDED.access_url,
			access_mode=EXCLUDED.access_mode,
			allowed_users_json=EXCLUDED.allowed_users_json,
			allowed_organizations_json=EXCLUDED.allowed_organizations_json,
			published=EXCLUDED.published,
			active_revision=EXCLUDED.active_revision,
			published_at=EXCLUDED.published_at
	`,
		item.ID,
		item.ProjectID,
		item.OwnerUserID,
		item.OwnerType,
		item.OwnerID,
		item.Kind,
		item.Name,
		item.Slug,
		item.Image,
		commandJSON,
		argsJSON,
		item.Port,
		item.PodName,
		item.ServiceName,
		item.Status,
		item.AccessURL,
		item.AccessMode,
		usersJSON,
		organizationsJSON,
		item.CreatedAt,
		item.Published,
		item.ActiveRevision,
		item.PublishedAt,
	)
	return err
}

func (s *Store) DeleteApp(id string) error {
	_, err := s.db.Exec(`DELETE FROM apps WHERE id=$1`, strings.TrimSpace(id))
	return err
}

func (s *Store) ListAppRevisions(appID string) ([]app.Revision, error) {
	rows, err := s.db.Query(`SELECT id, app_id, revision_number, snapshot_json, runtime_manifest_json, published_by, published_at, active FROM app_revisions WHERE app_id=$1 ORDER BY revision_number DESC`, strings.TrimSpace(appID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []app.Revision{}
	for rows.Next() {
		var item app.Revision
		var snapshotJSON []byte
		if err := rows.Scan(&item.ID, &item.AppID, &item.Number, &snapshotJSON, &item.RuntimeManifest, &item.PublishedBy, &item.PublishedAt, &item.Active); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(snapshotJSON, &item.Snapshot); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) CreateAppRevision(item app.Revision) error {
	snapshotJSON, _ := json.Marshal(item.Snapshot)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`UPDATE app_revisions SET active=FALSE WHERE app_id=$1`, item.AppID); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO app_revisions (id, app_id, revision_number, snapshot_json, runtime_manifest_json, published_by, published_at, active) VALUES ($1,$2,$3,$4,$5,$6,$7,TRUE)`,
		item.ID, item.AppID, item.Number, snapshotJSON, item.RuntimeManifest, item.PublishedBy, item.PublishedAt); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE apps SET published=TRUE, active_revision=$2, published_at=$3 WHERE id=$1`, item.AppID, item.Number, item.PublishedAt); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ActivateAppRevision(appID, revisionID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var number int
	var publishedAt time.Time
	if err = tx.QueryRow(`SELECT revision_number, published_at FROM app_revisions WHERE app_id=$1 AND id=$2`, appID, revisionID).Scan(&number, &publishedAt); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE app_revisions SET active=(id=$2) WHERE app_id=$1`, appID, revisionID); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE apps SET published=TRUE, active_revision=$2, published_at=$3 WHERE id=$1`, appID, number, publishedAt); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetBuildByID(id string) (build.Build, bool, error) {
	var b build.Build
	err := s.db.QueryRow(`SELECT id, project_id, git_repository, git_ref, dockerfile_path, dockerfile_content, context_path, destination_image, job_name, status, created_at, name, commit_sha, image_digest, failure_reason FROM builds WHERE id=$1`, strings.TrimSpace(id)).Scan(
		&b.ID,
		&b.ProjectID,
		&b.GitRepository,
		&b.GitRef,
		&b.DockerfilePath,
		&b.DockerfileContent,
		&b.ContextPath,
		&b.DestinationImage,
		&b.JobName,
		&b.Status,
		&b.CreatedAt,
		&b.Name,
		&b.CommitSHA,
		&b.ImageDigest,
		&b.FailureReason,
	)
	if err == sql.ErrNoRows {
		return build.Build{}, false, nil
	}
	if err != nil {
		return build.Build{}, false, err
	}
	return b, true, nil
}

func (s *Store) CreateBuild(b build.Build) error {
	_, err := s.db.Exec(`INSERT INTO builds (id, project_id, git_repository, git_ref, dockerfile_path, dockerfile_content, context_path, destination_image, job_name, status, created_at, name, commit_sha, image_digest, failure_reason) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		b.ID,
		b.ProjectID,
		b.GitRepository,
		b.GitRef,
		b.DockerfilePath,
		b.DockerfileContent,
		b.ContextPath,
		b.DestinationImage,
		b.JobName,
		b.Status,
		b.CreatedAt,
		b.Name,
		b.CommitSHA,
		b.ImageDigest,
		b.FailureReason,
	)
	return err
}

func (s *Store) UpsertBuild(b build.Build) error {
	_, err := s.db.Exec(`
		INSERT INTO builds (id, project_id, git_repository, git_ref, dockerfile_path, dockerfile_content, context_path, destination_image, job_name, status, created_at, name, commit_sha, image_digest, failure_reason)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT (id) DO UPDATE SET
			project_id=EXCLUDED.project_id,
			git_repository=EXCLUDED.git_repository,
			git_ref=EXCLUDED.git_ref,
			dockerfile_path=EXCLUDED.dockerfile_path,
			dockerfile_content=EXCLUDED.dockerfile_content,
			context_path=EXCLUDED.context_path,
			destination_image=EXCLUDED.destination_image,
			job_name=EXCLUDED.job_name,
			status=EXCLUDED.status,
			-- Kept rather than overwritten when the incoming value is empty.
			-- This statement is also how the reconciliation loop writes back a
			-- build it rediscovered from a Kubernetes job, and a job carries
			-- neither the name somebody typed nor the commit and digest
			-- established at submission. Assigning EXCLUDED unconditionally
			-- would blank all three on the next sweep.
			name=COALESCE(NULLIF(EXCLUDED.name, ''), builds.name),
			commit_sha=COALESCE(NULLIF(EXCLUDED.commit_sha, ''), builds.commit_sha),
			image_digest=COALESCE(NULLIF(EXCLUDED.image_digest, ''), builds.image_digest),
			failure_reason=COALESCE(NULLIF(EXCLUDED.failure_reason, ''), builds.failure_reason)
	`,
		b.ID,
		b.ProjectID,
		b.GitRepository,
		b.GitRef,
		b.DockerfilePath,
		b.DockerfileContent,
		b.ContextPath,
		b.DestinationImage,
		b.JobName,
		b.Status,
		b.CreatedAt,
		b.Name,
		b.CommitSHA,
		b.ImageDigest,
		b.FailureReason,
	)
	return err
}

func (s *Store) DeleteBuild(id string) error {
	_, err := s.db.Exec(`DELETE FROM builds WHERE id=$1`, strings.TrimSpace(id))
	return err
}

func (s *Store) ListJobs() ([]job.Job, error) {
	rows, err := s.db.Query(`SELECT id, project_id, name, image, image_digest, hardware_tier, command_json, args_json, datasets_json, extracts_json, repositories_json, rerun_of, divergences_json, job_name, status, result, completed_at, created_at, owner_user_id FROM jobs ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []job.Job{}
	for rows.Next() {
		var item job.Job
		var commandJSON, argsJSON, datasetsJSON, extractsJSON, repositoriesJSON, divergencesJSON []byte
		if err := rows.Scan(&item.ID, &item.ProjectID, &item.Name, &item.Image, &item.ImageDigest, &item.HardwareTier, &commandJSON, &argsJSON, &datasetsJSON, &extractsJSON, &repositoriesJSON, &item.RerunOf, &divergencesJSON, &item.JobName, &item.Status, &item.Result, &item.CompletedAt, &item.CreatedAt, &item.OwnerUserID); err != nil {
			return nil, err
		}
		if len(commandJSON) > 0 {
			_ = json.Unmarshal(commandJSON, &item.Command)
		}
		if len(argsJSON) > 0 {
			_ = json.Unmarshal(argsJSON, &item.Args)
		}
		item.Datasets = []job.Dataset{}
		if len(datasetsJSON) > 0 {
			_ = json.Unmarshal(datasetsJSON, &item.Datasets)
		}
		item.Extracts = []string{}
		if len(extractsJSON) > 0 {
			_ = json.Unmarshal(extractsJSON, &item.Extracts)
		}
		item.Repositories = []job.Repository{}
		if len(repositoriesJSON) > 0 {
			_ = json.Unmarshal(repositoriesJSON, &item.Repositories)
		}
		item.Divergences = []string{}
		if len(divergencesJSON) > 0 {
			_ = json.Unmarshal(divergencesJSON, &item.Divergences)
		}
		item.ResultAvailable = strings.TrimSpace(item.Result) != ""
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetJobByID(id string) (job.Job, bool, error) {
	var item job.Job
	var commandJSON, argsJSON, datasetsJSON, extractsJSON, repositoriesJSON, divergencesJSON []byte
	err := s.db.QueryRow(`SELECT id, project_id, name, image, image_digest, hardware_tier, command_json, args_json, datasets_json, extracts_json, repositories_json, rerun_of, divergences_json, job_name, status, result, completed_at, created_at, owner_user_id FROM jobs WHERE id=$1`, strings.TrimSpace(id)).Scan(
		&item.ID,
		&item.ProjectID,
		&item.Name,
		&item.Image,
		&item.ImageDigest,
		&item.HardwareTier,
		&commandJSON,
		&argsJSON,
		&datasetsJSON,
		&extractsJSON,
		&repositoriesJSON,
		&item.RerunOf,
		&divergencesJSON,
		&item.JobName,
		&item.Status,
		&item.Result,
		&item.CompletedAt,
		&item.CreatedAt,
		&item.OwnerUserID,
	)
	if err == sql.ErrNoRows {
		return job.Job{}, false, nil
	}
	if err != nil {
		return job.Job{}, false, err
	}
	if len(commandJSON) > 0 {
		_ = json.Unmarshal(commandJSON, &item.Command)
	}
	if len(argsJSON) > 0 {
		_ = json.Unmarshal(argsJSON, &item.Args)
	}
	item.Datasets = []job.Dataset{}
	if len(datasetsJSON) > 0 {
		_ = json.Unmarshal(datasetsJSON, &item.Datasets)
	}
	item.Extracts = []string{}
	if len(extractsJSON) > 0 {
		_ = json.Unmarshal(extractsJSON, &item.Extracts)
	}
	item.Repositories = []job.Repository{}
	if len(repositoriesJSON) > 0 {
		_ = json.Unmarshal(repositoriesJSON, &item.Repositories)
	}
	item.Divergences = []string{}
	if len(divergencesJSON) > 0 {
		_ = json.Unmarshal(divergencesJSON, &item.Divergences)
	}
	item.ResultAvailable = strings.TrimSpace(item.Result) != ""
	return item, true, nil
}

func (s *Store) CreateJob(item job.Job) error {
	commandJSON, _ := json.Marshal(item.Command)
	argsJSON, _ := json.Marshal(item.Args)
	datasetsJSON, _ := json.Marshal(nonNilDatasets(item.Datasets))
	extractsJSON, _ := json.Marshal(nonNilStrings(item.Extracts))
	repositoriesJSON, _ := json.Marshal(nonNilRepositories(item.Repositories))
	divergencesJSON, _ := json.Marshal(nonNilStrings(item.Divergences))
	_, err := s.db.Exec(`INSERT INTO jobs (id, project_id, name, image, image_digest, hardware_tier, command_json, args_json, datasets_json, extracts_json, repositories_json, rerun_of, divergences_json, job_name, status, result, completed_at, created_at, owner_user_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		item.ID,
		item.ProjectID,
		item.Name,
		item.Image,
		item.ImageDigest,
		item.HardwareTier,
		commandJSON,
		argsJSON,
		datasetsJSON,
		extractsJSON,
		repositoriesJSON,
		item.RerunOf,
		divergencesJSON,
		item.JobName,
		item.Status,
		item.Result,
		item.CompletedAt,
		item.CreatedAt,
		item.OwnerUserID,
	)
	return err
}

// nonNilDatasets keeps an empty list an empty list. A nil marshals to null,
// and a column that alternates between [] and null is a column every reader
// has to defend against.
func nonNilDatasets(items []job.Dataset) []job.Dataset {
	if items == nil {
		return []job.Dataset{}
	}
	return items
}

// Les deux memes garde-fous, pour la meme raison : une colonne JSONB qui recoit
// `null` au lieu de `[]` fait echouer la lecture suivante, et une provenance
// qu'on ne sait plus relire ne vaut pas mieux que pas de provenance.
func nonNilStrings(items []string) []string {
	if items == nil {
		return []string{}
	}
	return items
}

func nonNilRepositories(items []job.Repository) []job.Repository {
	if items == nil {
		return []job.Repository{}
	}
	return items
}

func (s *Store) UpsertJob(item job.Job) error {
	commandJSON, _ := json.Marshal(item.Command)
	argsJSON, _ := json.Marshal(item.Args)
	datasetsJSON, _ := json.Marshal(nonNilDatasets(item.Datasets))
	extractsJSON, _ := json.Marshal(nonNilStrings(item.Extracts))
	repositoriesJSON, _ := json.Marshal(nonNilRepositories(item.Repositories))
	divergencesJSON, _ := json.Marshal(nonNilStrings(item.Divergences))
	_, err := s.db.Exec(`
		INSERT INTO jobs (id, project_id, name, image, image_digest, hardware_tier, command_json, args_json, datasets_json, extracts_json, repositories_json, rerun_of, divergences_json, job_name, status, result, completed_at, created_at, owner_user_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
		ON CONFLICT (id) DO UPDATE SET
			project_id=EXCLUDED.project_id,
			name=EXCLUDED.name,
			image=EXCLUDED.image,
			-- Meme garde que les lignes de provenance plus bas, et que la
			-- table des builds. Ce n'est pas un defaut connu aujourd'hui - le
			-- veilleur repart de l'enregistrement stocke - mais c'est la forme
			-- exacte de deux pannes trouvees le 2026-11-23 : un upsert qui
			-- ecrit un champ que son auteur ne porte pas. Une empreinte
			-- resolue au lancement ne doit pas pouvoir etre effacee par une
			-- mise a jour de statut.
			image_digest=CASE WHEN EXCLUDED.image_digest = '' THEN jobs.image_digest ELSE EXCLUDED.image_digest END,
			hardware_tier=EXCLUDED.hardware_tier,
			command_json=EXCLUDED.command_json,
			args_json=EXCLUDED.args_json,
			-- Never overwritten with an empty list: the watcher that updates a
			-- job's status does not know what it read, and a status update
			-- must not erase the lineage.
			datasets_json=CASE WHEN EXCLUDED.datasets_json = '[]' THEN jobs.datasets_json ELSE EXCLUDED.datasets_json END,
			-- Meme garde pour les deux autres moities de la provenance, et pour
			-- la meme raison : le veilleur reecrit la ligne a chaque changement
			-- de statut sans rien savoir de ce que le run a lu ni clone.
			extracts_json=CASE WHEN EXCLUDED.extracts_json = '[]'::jsonb THEN jobs.extracts_json ELSE EXCLUDED.extracts_json END,
			repositories_json=CASE WHEN EXCLUDED.repositories_json = '[]'::jsonb THEN jobs.repositories_json ELSE EXCLUDED.repositories_json END,
			rerun_of=CASE WHEN EXCLUDED.rerun_of = '' THEN jobs.rerun_of ELSE EXCLUDED.rerun_of END,
			divergences_json=CASE WHEN EXCLUDED.divergences_json = '[]'::jsonb THEN jobs.divergences_json ELSE EXCLUDED.divergences_json END,
			job_name=EXCLUDED.job_name,
			status=EXCLUDED.status,
			result=EXCLUDED.result,
			completed_at=EXCLUDED.completed_at,
			-- Le lanceur ne se reecrit pas a vide : le veilleur qui met le
			-- statut a jour ne sait pas qui a lance.
			owner_user_id=CASE WHEN EXCLUDED.owner_user_id = '' THEN jobs.owner_user_id ELSE EXCLUDED.owner_user_id END
	`,
		item.ID,
		item.ProjectID,
		item.Name,
		item.Image,
		item.ImageDigest,
		item.HardwareTier,
		commandJSON,
		argsJSON,
		datasetsJSON,
		extractsJSON,
		repositoriesJSON,
		item.RerunOf,
		divergencesJSON,
		item.JobName,
		item.Status,
		item.Result,
		item.CompletedAt,
		item.CreatedAt,
		item.OwnerUserID,
	)
	return err
}

func (s *Store) DeleteJob(id string) error {
	_, err := s.db.Exec(`DELETE FROM jobs WHERE id=$1`, strings.TrimSpace(id))
	return err
}

func (s *Store) ListPods() ([]pod.Launch, error) {
	rows, err := s.db.Query(`SELECT id, project_id, pod_name, image, command_json, args_json, env_json, status, created_at FROM pods ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []pod.Launch{}
	for rows.Next() {
		var item pod.Launch
		var commandJSON, argsJSON, envJSON []byte
		if err := rows.Scan(&item.ID, &item.ProjectID, &item.PodName, &item.Image, &commandJSON, &argsJSON, &envJSON, &item.Status, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.Command = unmarshalStringSlice(commandJSON)
		item.Args = unmarshalStringSlice(argsJSON)
		item.Env = unmarshalStringMap(envJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) CreatePod(p pod.Launch) error {
	_, err := s.db.Exec(`INSERT INTO pods (id, project_id, pod_name, image, command_json, args_json, env_json, status, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		p.ID,
		p.ProjectID,
		p.PodName,
		p.Image,
		marshalJSON(p.Command),
		marshalJSON(p.Args),
		marshalJSON(p.Env),
		p.Status,
		p.CreatedAt,
	)
	return err
}

func (s *Store) ListWorkspaces() ([]workspace.Workspace, error) {
	rows, err := s.db.Query(`SELECT id, project_id, kind, name, image, image_digest, pod_name, service_name, pvc_name, pvc_class, pvc_size, pvc_mount_path, cpu, memory, status, access_url, access_token, created_at, owner_user_id FROM workspaces ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []workspace.Workspace{}
	for rows.Next() {
		var w workspace.Workspace
		if err := rows.Scan(
			&w.ID,
			&w.ProjectID,
			&w.Kind,
			&w.Name,
			&w.Image,
			&w.ImageDigest,
			&w.PodName,
			&w.ServiceName,
			&w.PVCName,
			&w.PVCClass,
			&w.PVCSize,
			&w.PVCMountPath,
			&w.CPU,
			&w.Memory,
			&w.Status,
			&w.AccessURL,
			&w.AccessToken,
			&w.CreatedAt,
			&w.OwnerUserID,
		); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) GetWorkspaceByID(id string) (workspace.Workspace, bool, error) {
	var w workspace.Workspace
	err := s.db.QueryRow(`SELECT id, project_id, kind, name, image, image_digest, pod_name, service_name, pvc_name, pvc_class, pvc_size, pvc_mount_path, cpu, memory, status, access_url, access_token, created_at, owner_user_id FROM workspaces WHERE id=$1`, strings.TrimSpace(id)).Scan(
		&w.ID,
		&w.ProjectID,
		&w.Kind,
		&w.Name,
		&w.Image,
		&w.ImageDigest,
		&w.PodName,
		&w.ServiceName,
		&w.PVCName,
		&w.PVCClass,
		&w.PVCSize,
		&w.PVCMountPath,
		&w.CPU,
		&w.Memory,
		&w.Status,
		&w.AccessURL,
		&w.AccessToken,
		&w.CreatedAt,
		&w.OwnerUserID,
	)
	if err == sql.ErrNoRows {
		return workspace.Workspace{}, false, nil
	}
	if err != nil {
		return workspace.Workspace{}, false, err
	}
	return w, true, nil
}

func (s *Store) CreateWorkspace(w workspace.Workspace) error {
	_, err := s.db.Exec(`INSERT INTO workspaces (id, project_id, kind, name, image, image_digest, pod_name, service_name, pvc_name, pvc_class, pvc_size, pvc_mount_path, cpu, memory, status, access_url, access_token, created_at, owner_user_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
		w.ID,
		w.ProjectID,
		w.Kind,
		w.Name,
		w.Image,
		w.ImageDigest,
		w.PodName,
		w.ServiceName,
		w.PVCName,
		w.PVCClass,
		w.PVCSize,
		w.PVCMountPath,
		w.CPU,
		w.Memory,
		w.Status,
		w.AccessURL,
		w.AccessToken,
		w.CreatedAt,
		w.OwnerUserID,
	)
	return err
}

func (s *Store) DeleteWorkspace(id string) error {
	_, err := s.db.Exec(`DELETE FROM workspaces WHERE id=$1`, strings.TrimSpace(id))
	return err
}

func (s *Store) CreateSession(item session.Session) error {
	_, err := s.db.Exec(`INSERT INTO sessions (token, identity, expires_at) VALUES ($1,$2,$3) ON CONFLICT (token) DO UPDATE SET identity=EXCLUDED.identity, expires_at=EXCLUDED.expires_at`, item.Token, item.Identity, item.ExpiresAt)
	return err
}

func (s *Store) GetSession(token string) (session.Session, bool, error) {
	var item session.Session
	err := s.db.QueryRow(`SELECT token, identity, expires_at FROM sessions WHERE token=$1`, strings.TrimSpace(token)).Scan(&item.Token, &item.Identity, &item.ExpiresAt)
	if err == sql.ErrNoRows {
		return session.Session{}, false, nil
	}
	if err != nil {
		return session.Session{}, false, err
	}
	return item, true, nil
}

func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token=$1`, strings.TrimSpace(token))
	return err
}

func (s *Store) CreateAuditEvent(event audit.Event) error {
	detailsJSON, _ := json.Marshal(event.Details)
	_, err := s.db.Exec(`INSERT INTO audit_events (id, occurred_at, actor_user_id, actor_ip, actor_user_agent, action, resource_type, resource_id, project_id, outcome, error_code, details_json) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		event.ID,
		event.OccurredAt,
		event.ActorUserID,
		event.ActorIP,
		event.ActorAgent,
		event.Action,
		event.ResourceType,
		event.ResourceID,
		event.ProjectID,
		event.Outcome,
		event.ErrorCode,
		detailsJSON,
	)
	return err
}

// auditQuery builds the same filter for both the paged read and the stream, so
// a backup cannot silently apply different rules from the screen.
func auditQuery(filter storepkg.AuditFilter, limited bool) (string, []any) {
	clauses := []string{"1=1"}
	args := []any{}
	nextArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.Since != nil {
		clauses = append(clauses, "occurred_at >= "+nextArg(*filter.Since))
	}
	if filter.Until != nil {
		clauses = append(clauses, "occurred_at <= "+nextArg(*filter.Until))
	}
	if v := strings.TrimSpace(filter.Action); v != "" {
		clauses = append(clauses, "action = "+nextArg(v))
	}
	if v := strings.TrimSpace(filter.ActorUserID); v != "" {
		clauses = append(clauses, "actor_user_id = "+nextArg(v))
	}
	if v := strings.TrimSpace(filter.ResourceID); v != "" {
		clauses = append(clauses, "resource_id = "+nextArg(v))
	}
	if v := strings.TrimSpace(filter.ProjectID); v != "" {
		clauses = append(clauses, "project_id = "+nextArg(v))
	}
	query := `SELECT id, occurred_at, actor_user_id, actor_ip, actor_user_agent, action, resource_type, resource_id, project_id, outcome, error_code, details_json
		FROM audit_events
		WHERE ` + strings.Join(clauses, " AND ") + `
		ORDER BY occurred_at DESC`
	if limited {
		limit := filter.Limit
		if limit <= 0 || limit > 500 {
			limit = 200
		}
		query += "\n\t\tLIMIT " + nextArg(limit)
	}
	return query, args
}

func scanAuditEvent(rows interface{ Scan(...any) error }) (audit.Event, error) {
	var item audit.Event
	var detailsJSON []byte
	if err := rows.Scan(
		&item.ID, &item.OccurredAt, &item.ActorUserID, &item.ActorIP, &item.ActorAgent,
		&item.Action, &item.ResourceType, &item.ResourceID, &item.ProjectID,
		&item.Outcome, &item.ErrorCode, &detailsJSON,
	); err != nil {
		return audit.Event{}, err
	}
	if len(detailsJSON) > 0 {
		_ = json.Unmarshal(detailsJSON, &item.Details)
	}
	return item, nil
}

// StreamAuditEvents walks every matching event without building a slice.
func (s *Store) StreamAuditEvents(filter storepkg.AuditFilter, visit func(audit.Event) error) error {
	query, args := auditQuery(filter, false)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanAuditEvent(rows)
		if err != nil {
			return err
		}
		if err := visit(item); err != nil {
			return err
		}
	}
	return rows.Err()
}

// UsageSummary aggregates the audit over a period, in four passes.
//
// Four small queries rather than one wide one: each answers a different
// question at a different grain, and a join across them would multiply rows
// before grouping them back down. Everything is bounded by the period, so the
// cost follows what is being looked at rather than the size of the table.
func (s *Store) UsageSummary(since, until time.Time) (storepkg.UsageReport, error) {
	report := storepkg.UsageReport{Since: since, Until: until}

	// What the audit actually holds, over its whole life rather than the
	// period: a report over ninety days on an installation whose records begin
	// twelve days ago is not a quiet quarter, and the screen has to be able to
	// say which of the two it is looking at.
	var coversSince, coversUntil sql.NullTime
	if err := s.db.QueryRow(`SELECT MIN(occurred_at), MAX(occurred_at) FROM audit_events`).
		Scan(&coversSince, &coversUntil); err != nil {
		return report, err
	}
	if coversSince.Valid {
		report.CoversSince = coversSince.Time
	}
	if coversUntil.Valid {
		report.CoversUntil = coversUntil.Time
	}

	if err := s.db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE occurred_at >= $1 AND occurred_at <= $2`,
		since, until).Scan(&report.TotalEvents); err != nil {
		return report, err
	}

	people, err := s.db.Query(`SELECT actor_user_id, COUNT(*), MAX(occurred_at)
		FROM audit_events
		WHERE occurred_at >= $1 AND occurred_at <= $2 AND actor_user_id <> ''
		GROUP BY actor_user_id
		ORDER BY COUNT(*) DESC`, since, until)
	if err != nil {
		return report, err
	}
	defer people.Close()
	for people.Next() {
		var actor storepkg.UsageActor
		if err := people.Scan(&actor.Actor, &actor.Events, &actor.LastSeen); err != nil {
			return report, err
		}
		report.People = append(report.People, actor)
	}
	if err := people.Err(); err != nil {
		return report, err
	}

	actions, err := s.db.Query(`SELECT action, COUNT(*)
		FROM audit_events
		WHERE occurred_at >= $1 AND occurred_at <= $2
		GROUP BY action
		ORDER BY COUNT(*) DESC`, since, until)
	if err != nil {
		return report, err
	}
	defer actions.Close()
	for actions.Next() {
		var action storepkg.UsageAction
		if err := actions.Scan(&action.Action, &action.Count); err != nil {
			return report, err
		}
		report.Actions = append(report.Actions, action)
	}
	if err := actions.Err(); err != nil {
		return report, err
	}

	// COUNT(DISTINCT actor) is what keeps a bulk import from deciding the
	// shape of the week. See UsageReport.
	daily, err := s.db.Query(`SELECT date_trunc('day', occurred_at) AS day,
			COUNT(DISTINCT actor_user_id) FILTER (WHERE actor_user_id <> ''),
			COUNT(*)
		FROM audit_events
		WHERE occurred_at >= $1 AND occurred_at <= $2
		GROUP BY day
		ORDER BY day`, since, until)
	if err != nil {
		return report, err
	}
	defer daily.Close()
	for daily.Next() {
		var day storepkg.UsageDay
		if err := daily.Scan(&day.Day, &day.People, &day.Events); err != nil {
			return report, err
		}
		report.Daily = append(report.Daily, day)
	}
	return report, daily.Err()
}

func (s *Store) UpsertDatasetSize(entry storepkg.DatasetSize) error {
	_, err := s.db.Exec(`INSERT INTO dataset_sizes (dataset_id, bytes, objects, measured_at, failure)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (dataset_id) DO UPDATE SET
			bytes = EXCLUDED.bytes, objects = EXCLUDED.objects,
			measured_at = EXCLUDED.measured_at, failure = EXCLUDED.failure`,
		entry.DatasetID, entry.Bytes, entry.Objects, entry.MeasuredAt, entry.Failure)
	return err
}

func (s *Store) ListDatasetSizes() ([]storepkg.DatasetSize, error) {
	rows, err := s.db.Query(`SELECT dataset_id, bytes, objects, measured_at, failure FROM dataset_sizes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sizes []storepkg.DatasetSize
	for rows.Next() {
		var entry storepkg.DatasetSize
		if err := rows.Scan(&entry.DatasetID, &entry.Bytes, &entry.Objects, &entry.MeasuredAt, &entry.Failure); err != nil {
			return nil, err
		}
		sizes = append(sizes, entry)
	}
	return sizes, rows.Err()
}

// LastSeenByActor answers "when did each account last sign in", in one pass.
//
// Aggregated in the database rather than by reading the events out: the table
// reaches hundreds of thousands of rows on an installation that has been up a
// while, and an administration screen must not pay for that to draw a column.
//
// Only successful sign-ins count. A string of failures is worth knowing about,
// but it is not evidence that somebody is using the platform, and showing it as
// "last seen" would say the opposite of what happened.
func (s *Store) LastSeenByActor() (map[string]storepkg.LastSeen, error) {
	// MIN and MAX in one pass: first-seen is the same scan as last-seen, and
	// a second query for it would read the whole login history twice.
	rows, err := s.db.Query(`SELECT actor_user_id, MIN(occurred_at), MAX(occurred_at), COUNT(*)
		FROM audit_events
		WHERE action = 'auth.login' AND outcome = 'success'
		GROUP BY actor_user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := map[string]storepkg.LastSeen{}
	for rows.Next() {
		var actor string
		var first, at time.Time
		var count int
		if err := rows.Scan(&actor, &first, &at, &count); err != nil {
			return nil, err
		}
		seen[actor] = storepkg.LastSeen{First: first, At: at, Count: count}
	}
	return seen, rows.Err()
}

func (s *Store) ListAuditEvents(filter storepkg.AuditFilter) ([]audit.Event, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	clauses := []string{"1=1"}
	args := []any{}
	nextArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.Since != nil {
		clauses = append(clauses, "occurred_at >= "+nextArg(*filter.Since))
	}
	if filter.Until != nil {
		clauses = append(clauses, "occurred_at <= "+nextArg(*filter.Until))
	}
	if v := strings.TrimSpace(filter.Action); v != "" {
		clauses = append(clauses, "action = "+nextArg(v))
	}
	if v := strings.TrimSpace(filter.ActorUserID); v != "" {
		clauses = append(clauses, "actor_user_id = "+nextArg(v))
	}
	if v := strings.TrimSpace(filter.ResourceID); v != "" {
		clauses = append(clauses, "resource_id = "+nextArg(v))
	}
	if v := strings.TrimSpace(filter.ProjectID); v != "" {
		clauses = append(clauses, "project_id = "+nextArg(v))
	}
	query := `SELECT id, occurred_at, actor_user_id, actor_ip, actor_user_agent, action, resource_type, resource_id, project_id, outcome, error_code, details_json
		FROM audit_events
		WHERE ` + strings.Join(clauses, " AND ") + `
		ORDER BY occurred_at DESC
		LIMIT ` + nextArg(limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []audit.Event{}
	for rows.Next() {
		var item audit.Event
		var detailsJSON []byte
		if err := rows.Scan(
			&item.ID,
			&item.OccurredAt,
			&item.ActorUserID,
			&item.ActorIP,
			&item.ActorAgent,
			&item.Action,
			&item.ResourceType,
			&item.ResourceID,
			&item.ProjectID,
			&item.Outcome,
			&item.ErrorCode,
			&detailsJSON,
		); err != nil {
			return nil, err
		}
		if len(detailsJSON) > 0 {
			_ = json.Unmarshal(detailsJSON, &item.Details)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ListEgressRules() ([]egress.Rule, error) {
	rows, err := s.db.Query(`SELECT id, project_id, requester_id, subject_type, subject_id, profile, destination, port, protocol, workload_types_json, justification, status, reviewer_id, decision_note, expires_at, created_at, updated_at FROM egress_rules ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanEgressRules(rows)
}

func (s *Store) ListEgressRulesByProject(projectID string) ([]egress.Rule, error) {
	rows, err := s.db.Query(`SELECT id, project_id, requester_id, subject_type, subject_id, profile, destination, port, protocol, workload_types_json, justification, status, reviewer_id, decision_note, expires_at, created_at, updated_at FROM egress_rules WHERE project_id=$1 ORDER BY updated_at DESC`, strings.TrimSpace(projectID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanEgressRules(rows)
}

func (s *Store) GetEgressRuleByID(id string) (egress.Rule, bool, error) {
	row := s.db.QueryRow(`SELECT id, project_id, requester_id, subject_type, subject_id, profile, destination, port, protocol, workload_types_json, justification, status, reviewer_id, decision_note, expires_at, created_at, updated_at FROM egress_rules WHERE id=$1`, strings.TrimSpace(id))
	item, err := scanEgressRule(row)
	if err == sql.ErrNoRows {
		return egress.Rule{}, false, nil
	}
	if err != nil {
		return egress.Rule{}, false, err
	}
	return item, true, nil
}

func (s *Store) CreateEgressRule(item egress.Rule) error {
	workloadTypesJSON, _ := json.Marshal(item.WorkloadTypes)
	_, err := s.db.Exec(`INSERT INTO egress_rules (id, project_id, requester_id, subject_type, subject_id, profile, destination, port, protocol, workload_types_json, justification, status, reviewer_id, decision_note, expires_at, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		item.ID, item.ProjectID, item.RequesterID, item.SubjectType, item.SubjectID, item.Profile, item.Destination, item.Port, item.Protocol, workloadTypesJSON, item.Justification, item.Status, item.ReviewerID, item.DecisionNote, item.ExpiresAt, item.CreatedAt, item.UpdatedAt,
	)
	return err
}

func (s *Store) UpdateEgressRuleDecision(id, status, reviewerID, note string) error {
	_, err := s.db.Exec(`UPDATE egress_rules SET status=$2, reviewer_id=$3, decision_note=$4, updated_at=$5 WHERE id=$1`,
		strings.TrimSpace(id),
		strings.ToLower(strings.TrimSpace(status)),
		strings.TrimSpace(reviewerID),
		strings.TrimSpace(note),
		time.Now().UTC(),
	)
	return err
}

type egressRuleScanner interface {
	Scan(dest ...any) error
}

func scanEgressRules(rows *sql.Rows) ([]egress.Rule, error) {
	out := []egress.Rule{}
	for rows.Next() {
		item, err := scanEgressRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func scanEgressRule(scanner egressRuleScanner) (egress.Rule, error) {
	var item egress.Rule
	var workloadTypesJSON []byte
	err := scanner.Scan(&item.ID, &item.ProjectID, &item.RequesterID, &item.SubjectType, &item.SubjectID, &item.Profile, &item.Destination, &item.Port, &item.Protocol, &workloadTypesJSON, &item.Justification, &item.Status, &item.ReviewerID, &item.DecisionNote, &item.ExpiresAt, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return egress.Rule{}, err
	}
	if len(workloadTypesJSON) > 0 {
		_ = json.Unmarshal(workloadTypesJSON, &item.WorkloadTypes)
	}
	return item, nil
}

func (s *Store) ListByUser(userID string) ([]secret.Secret, error) {
	rows, err := s.db.Query(`SELECT id, user_id, name, type, value_encrypted, expires_at, created_at, updated_at FROM user_secrets WHERE user_id=$1 ORDER BY updated_at DESC`, strings.TrimSpace(userID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []secret.Secret{}
	for rows.Next() {
		var item secret.Secret
		if err := rows.Scan(&item.ID, &item.UserID, &item.Name, &item.Type, &item.ValueEncrypted, &item.ExpiresAt, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListAllSecrets returns every secret across users, for backup. The encrypted
// value is included: a backup without it cannot restore anything, and it stays
// unreadable without the master key held outside the backup.
func (s *Store) ListAllSecrets() ([]secret.Secret, error) {
	rows, err := s.db.Query(`SELECT id, user_id, name, type, value_encrypted, expires_at, created_at, updated_at FROM user_secrets ORDER BY user_id, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []secret.Secret{}
	for rows.Next() {
		var item secret.Secret
		if err := rows.Scan(&item.ID, &item.UserID, &item.Name, &item.Type, &item.ValueEncrypted, &item.ExpiresAt, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetByName(userID, name string) (secret.Secret, bool, error) {
	var item secret.Secret
	err := s.db.QueryRow(`SELECT id, user_id, name, type, value_encrypted, expires_at, created_at, updated_at FROM user_secrets WHERE user_id=$1 AND name=$2`, strings.TrimSpace(userID), strings.TrimSpace(name)).Scan(
		&item.ID,
		&item.UserID,
		&item.Name,
		&item.Type,
		&item.ValueEncrypted,
		&item.ExpiresAt,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return secret.Secret{}, false, nil
	}
	if err != nil {
		return secret.Secret{}, false, err
	}
	return item, true, nil
}

func (s *Store) Upsert(item secret.Secret) error {
	_, err := s.db.Exec(`
		INSERT INTO user_secrets (id, user_id, name, type, value_encrypted, expires_at, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (user_id, name) DO UPDATE SET
			type=EXCLUDED.type,
			value_encrypted=EXCLUDED.value_encrypted,
			expires_at=EXCLUDED.expires_at,
			updated_at=EXCLUDED.updated_at
	`, item.ID, item.UserID, item.Name, item.Type, item.ValueEncrypted, item.ExpiresAt, item.CreatedAt, item.UpdatedAt)
	return err
}

func (s *Store) Delete(userID, name string) error {
	_, err := s.db.Exec(`DELETE FROM user_secrets WHERE user_id=$1 AND name=$2`, strings.TrimSpace(userID), strings.TrimSpace(name))
	return err
}

func (s *Store) ListDatasetsBySubjects(subjects []dataset.Subject) ([]dataset.Dataset, error) {
	conditions := []string{}
	args := []any{}
	for _, subject := range subjects {
		if strings.TrimSpace(subject.ID) == "" {
			continue
		}
		args = append(args, strings.TrimSpace(subject.Type), strings.TrimSpace(subject.ID))
		n := len(args)
		conditions = append(conditions, fmt.Sprintf("(d.owner_type=$%d AND d.owner_id=$%d) OR EXISTS (SELECT 1 FROM dataset_access a WHERE a.dataset_id=d.id AND a.subject_type=$%d AND a.subject_id=$%d)", n-1, n, n-1, n))
	}
	if len(conditions) == 0 {
		return []dataset.Dataset{}, nil
	}
	ownerConditions := []string{}
	writerConditions := []string{}
	for i := 0; i < len(args); i += 2 {
		ownerConditions = append(ownerConditions, fmt.Sprintf("(d.owner_type=$%d AND d.owner_id=$%d)", i+1, i+2))
		writerConditions = append(writerConditions, fmt.Sprintf("EXISTS (SELECT 1 FROM dataset_access a WHERE a.dataset_id=d.id AND a.subject_type=$%d AND a.subject_id=$%d AND a.role='writer')", i+1, i+2))
	}
	query := `SELECT d.id, d.owner_user_id, d.owner_type, d.owner_id, d.name, d.description, d.bucket, d.prefix, d.provider, d.classification, d.endpoint, d.region, d.credential_name, d.credential_user_id, d.created_at, d.updated_at,
		CASE WHEN ` + strings.Join(ownerConditions, " OR ") + ` THEN 'owner' WHEN ` + strings.Join(writerConditions, " OR ") + ` THEN 'writer' ELSE 'reader' END
		FROM datasets d
		WHERE ` + strings.Join(conditions, " OR ") + ` ORDER BY d.updated_at DESC`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []dataset.Dataset{}
	for rows.Next() {
		var item dataset.Dataset
		if err := rows.Scan(&item.ID, &item.OwnerUserID, &item.OwnerType, &item.OwnerID, &item.Name, &item.Description, &item.Bucket, &item.Prefix, &item.Provider, &item.Classification, &item.Endpoint, &item.Region, &item.CredentialName, &item.CredentialUserID, &item.CreatedAt, &item.UpdatedAt, &item.AccessRole); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ListAllDatasets() ([]dataset.Dataset, error) {
	rows, err := s.db.Query(`SELECT id, owner_user_id, owner_type, owner_id, name, description, bucket, prefix, provider, classification, endpoint, region, credential_name, credential_user_id, path_layout_json, created_at, updated_at FROM datasets ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []dataset.Dataset{}
	for rows.Next() {
		var item dataset.Dataset
		var layout []byte
		if err := rows.Scan(&item.ID, &item.OwnerUserID, &item.OwnerType, &item.OwnerID, &item.Name, &item.Description, &item.Bucket, &item.Prefix, &item.Provider, &item.Classification, &item.Endpoint, &item.Region, &item.CredentialName, &item.CredentialUserID, &layout, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		item.PathLayout = decodePathLayout(layout)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetDatasetByID(id string) (dataset.Dataset, bool, error) {
	var item dataset.Dataset
	var layout []byte
	err := s.db.QueryRow(`SELECT id, owner_user_id, owner_type, owner_id, name, description, bucket, prefix, provider, classification, endpoint, region, credential_name, credential_user_id, path_layout_json, created_at, updated_at FROM datasets WHERE id=$1`, strings.TrimSpace(id)).Scan(
		&item.ID,
		&item.OwnerUserID,
		&item.OwnerType,
		&item.OwnerID,
		&item.Name,
		&item.Description,
		&item.Bucket,
		&item.Prefix,
		&item.Provider,
		&item.Classification,
		&item.Endpoint,
		&item.Region,
		&item.CredentialName,
		&item.CredentialUserID,
		&layout,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return dataset.Dataset{}, false, nil
	}
	if err != nil {
		return dataset.Dataset{}, false, err
	}
	item.PathLayout = decodePathLayout(layout)
	return item, true, nil
}

func (s *Store) CreateDataset(item dataset.Dataset) error {
	_, err := s.db.Exec(`INSERT INTO datasets (id, owner_user_id, owner_type, owner_id, name, description, bucket, prefix, provider, classification, endpoint, region, credential_name, credential_user_id, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		item.ID,
		item.OwnerUserID,
		item.OwnerType,
		item.OwnerID,
		item.Name,
		item.Description,
		item.Bucket,
		item.Prefix,
		item.Provider,
		item.Classification,
		item.Endpoint,
		item.Region,
		item.CredentialName,
		item.CredentialUserID,
		item.CreatedAt,
		item.UpdatedAt,
	)
	return err
}

// SetDatasetPathLayout writes how this dataset's paths are read, or clears it
// so the platform falls back to its compiled rule.
func (s *Store) SetDatasetPathLayout(datasetID string, layout *dataset.PathLayout) error {
	var encoded any
	if layout != nil {
		raw, err := json.Marshal(layout)
		if err != nil {
			return err
		}
		encoded = raw
	}
	result, err := s.db.Exec(`UPDATE datasets SET path_layout_json=$2, updated_at=NOW() WHERE id=$1`,
		strings.TrimSpace(datasetID), encoded)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetDatasetCard writes the declared card, or clears it.
//
// The version is the caller's: this layer stores what it is handed. Deciding
// that an edit is an edit belongs with whoever read the previous version, not
// with the statement that writes a row.
func (s *Store) SetOntologyCard(ontologyID string, card *ontology.Card) error {
	var encoded any
	if card != nil && card.Declared() {
		raw, err := json.Marshal(card)
		if err != nil {
			return err
		}
		encoded = raw
	}
	result, err := s.db.Exec(`UPDATE ontologies SET card_json=$2, updated_at=NOW() WHERE id=$1`,
		strings.TrimSpace(ontologyID), encoded)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetDatasetStructureScan records what one audited pass found, or clears it.
func (s *Store) SetOntologyStructureScan(ontologyID string, scan *ontology.StructureScan) error {
	var encoded any
	if scan != nil {
		raw, err := json.Marshal(scan)
		if err != nil {
			return err
		}
		encoded = raw
	}
	result, err := s.db.Exec(`UPDATE ontologies SET structure_scan_json=$2, updated_at=NOW() WHERE id=$1`,
		strings.TrimSpace(ontologyID), encoded)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func decodeStructureScan(raw []byte) *ontology.StructureScan {
	if len(raw) == 0 {
		return nil
	}
	var scan ontology.StructureScan
	if err := json.Unmarshal(raw, &scan); err != nil {
		return nil
	}
	return &scan
}

// decodeCard reads a stored card back, and an unreadable one as none - for
// decodePathLayout's reason: a dataset whose card cannot be parsed must still
// list.
func decodeCard(raw []byte) *ontology.Card {
	if len(raw) == 0 {
		return nil
	}
	var card ontology.Card
	if err := json.Unmarshal(raw, &card); err != nil {
		return nil
	}
	if !card.Declared() {
		return nil
	}
	return &card
}

// decodePathLayout turns a stored rule back into one, and a missing or
// unreadable one into none - a dataset whose layout cannot be parsed is read
// by the compiled rule, which is worse than the stored one and far better than
// a dataset that refuses to list.
func decodePathLayout(raw []byte) *dataset.PathLayout {
	if len(raw) == 0 {
		return nil
	}
	var layout dataset.PathLayout
	if err := json.Unmarshal(raw, &layout); err != nil {
		return nil
	}
	if !layout.Declared() {
		return nil
	}
	return &layout
}

func (s *Store) UpdateDatasetMetadata(datasetID, name, description string) error {
	_, err := s.db.Exec(`UPDATE datasets SET name=$2, description=$3, updated_at=$4 WHERE id=$1`, strings.TrimSpace(datasetID), strings.TrimSpace(name), strings.TrimSpace(description), time.Now().UTC())
	return err
}

func (s *Store) UpdateDatasetOwner(datasetID, ownerType, ownerID string) error {
	_, err := s.db.Exec(`UPDATE datasets SET owner_type=$2, owner_id=$3, owner_user_id=CASE WHEN $2='user' THEN $3 ELSE owner_user_id END, updated_at=$4 WHERE id=$1`, strings.TrimSpace(datasetID), strings.TrimSpace(ownerType), strings.TrimSpace(ownerID), time.Now().UTC())
	return err
}

func (s *Store) DeleteDataset(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM project_datasets WHERE dataset_id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM dataset_access WHERE dataset_id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	// And the measurement, which outlived its dataset.
	//
	// The nightly sampler writes one row per dataset and this deletion left
	// them: the DC carried four, from the day eight regulated buckets were
	// withdrawn, and the platform's own orphan check failed every night for a
	// week over rows nothing could ever offer to remove. The grants above are
	// deleted here for the same reason; the dependent tables added since -
	// extract and datasource permissions, extract members - carry ON DELETE
	// CASCADE and need no line.
	if _, err := tx.Exec(`DELETE FROM dataset_sizes WHERE dataset_id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM datasets WHERE id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListDatasetAccess(datasetID string) ([]dataset.Access, error) {
	rows, err := s.db.Query(`SELECT dataset_id, user_id, subject_type, subject_id, role, created_at, updated_at FROM dataset_access WHERE dataset_id=$1 ORDER BY subject_type, subject_id`, strings.TrimSpace(datasetID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []dataset.Access{}
	for rows.Next() {
		var item dataset.Access
		if err := rows.Scan(&item.DatasetID, &item.UserID, &item.SubjectType, &item.SubjectID, &item.Role, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetDatasetAccess(datasetID, subjectType, subjectID string) (dataset.Access, bool, error) {
	var item dataset.Access
	err := s.db.QueryRow(`SELECT dataset_id, user_id, subject_type, subject_id, role, created_at, updated_at FROM dataset_access WHERE dataset_id=$1 AND subject_type=$2 AND subject_id=$3`, strings.TrimSpace(datasetID), strings.TrimSpace(subjectType), strings.TrimSpace(subjectID)).Scan(&item.DatasetID, &item.UserID, &item.SubjectType, &item.SubjectID, &item.Role, &item.CreatedAt, &item.UpdatedAt)
	if err == sql.ErrNoRows {
		return dataset.Access{}, false, nil
	}
	return item, err == nil, err
}

func (s *Store) SetDatasetAccess(item dataset.Access) error {
	_, err := s.db.Exec(`INSERT INTO dataset_access (dataset_id,user_id,subject_type,subject_id,role,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (dataset_id,subject_type,subject_id) DO UPDATE SET role=EXCLUDED.role,updated_at=EXCLUDED.updated_at`, item.DatasetID, item.SubjectID, item.SubjectType, item.SubjectID, item.Role, item.CreatedAt, item.UpdatedAt)
	return err
}

func (s *Store) DeleteDatasetAccess(datasetID, subjectType, subjectID string) error {
	_, err := s.db.Exec(`DELETE FROM dataset_access WHERE dataset_id=$1 AND subject_type=$2 AND subject_id=$3`, strings.TrimSpace(datasetID), strings.TrimSpace(subjectType), strings.TrimSpace(subjectID))
	return err
}

func (s *Store) ListOntologiesBySubjects(subjects []ontology.Subject) ([]ontology.Ontology, error) {
	conditions := []string{}
	args := []any{}
	for _, subject := range subjects {
		if strings.TrimSpace(subject.ID) == "" {
			continue
		}
		args = append(args, strings.TrimSpace(subject.Type), strings.TrimSpace(subject.ID))
		n := len(args)
		conditions = append(conditions, fmt.Sprintf("(o.owner_type=$%d AND o.owner_id=$%d) OR EXISTS (SELECT 1 FROM ontology_access a WHERE a.ontology_id=o.id AND a.subject_type=$%d AND a.subject_id=$%d)", n-1, n, n-1, n))
	}
	if len(conditions) == 0 {
		return []ontology.Ontology{}, nil
	}
	ownerConditions := []string{}
	writerConditions := []string{}
	for i := 0; i < len(args); i += 2 {
		ownerConditions = append(ownerConditions, fmt.Sprintf("(o.owner_type=$%d AND o.owner_id=$%d)", i+1, i+2))
		writerConditions = append(writerConditions, fmt.Sprintf("EXISTS (SELECT 1 FROM ontology_access a WHERE a.ontology_id=o.id AND a.subject_type=$%d AND a.subject_id=$%d AND a.role='writer')", i+1, i+2))
	}
	query := `SELECT o.id, o.owner_user_id, o.owner_type, o.owner_id, o.name, o.description, o.source_type, o.source_id, o.source_name, o.inference_profile, o.status, o.manifest_json, o.card_json, o.structure_scan_json, o.created_at, o.updated_at,
		CASE WHEN ` + strings.Join(ownerConditions, " OR ") + ` THEN 'owner' WHEN ` + strings.Join(writerConditions, " OR ") + ` THEN 'writer' ELSE 'reader' END
		FROM ontologies o
		WHERE ` + strings.Join(conditions, " OR ") + ` ORDER BY o.updated_at DESC`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ontology.Ontology{}
	for rows.Next() {
		var item ontology.Ontology
		var card, structure []byte
		if err := rows.Scan(&item.ID, &item.OwnerUserID, &item.OwnerType, &item.OwnerID, &item.Name, &item.Description, &item.SourceType, &item.SourceID, &item.SourceName, &item.InferenceProfile, &item.Status, &item.Manifest, &card, &structure, &item.CreatedAt, &item.UpdatedAt, &item.AccessRole); err != nil {
			return nil, err
		}
		item.Card = decodeCard(card)
		item.Structure = decodeStructureScan(structure)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ListAllOntologies() ([]ontology.Ontology, error) {
	rows, err := s.db.Query(`SELECT id, owner_user_id, owner_type, owner_id, name, description, source_type, source_id, source_name, inference_profile, status, manifest_json, card_json, structure_scan_json, created_at, updated_at FROM ontologies ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ontology.Ontology{}
	for rows.Next() {
		var item ontology.Ontology
		var card, structure []byte
		if err := rows.Scan(&item.ID, &item.OwnerUserID, &item.OwnerType, &item.OwnerID, &item.Name, &item.Description, &item.SourceType, &item.SourceID, &item.SourceName, &item.InferenceProfile, &item.Status, &item.Manifest, &card, &structure, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		item.Card = decodeCard(card)
		item.Structure = decodeStructureScan(structure)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetOntologyByID(id string) (ontology.Ontology, bool, error) {
	var item ontology.Ontology
	var card, structure []byte
	err := s.db.QueryRow(`SELECT id, owner_user_id, owner_type, owner_id, name, description, source_type, source_id, source_name, inference_profile, status, manifest_json, card_json, structure_scan_json, created_at, updated_at FROM ontologies WHERE id=$1`, strings.TrimSpace(id)).Scan(
		&item.ID, &item.OwnerUserID, &item.OwnerType, &item.OwnerID, &item.Name, &item.Description, &item.SourceType, &item.SourceID, &item.SourceName, &item.InferenceProfile, &item.Status, &item.Manifest, &card, &structure, &item.CreatedAt, &item.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return ontology.Ontology{}, false, nil
	}
	if err != nil {
		return ontology.Ontology{}, false, err
	}
	item.Card = decodeCard(card)
	item.Structure = decodeStructureScan(structure)
	return item, true, nil
}

func (s *Store) CreateOntology(item ontology.Ontology) error {
	_, err := s.db.Exec(`INSERT INTO ontologies (id, owner_user_id, owner_type, owner_id, name, description, source_type, source_id, source_name, inference_profile, status, manifest_json, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		item.ID, item.OwnerUserID, item.OwnerType, item.OwnerID, item.Name, item.Description, item.SourceType, item.SourceID, item.SourceName, item.InferenceProfile, item.Status, item.Manifest, item.CreatedAt, item.UpdatedAt)
	return err
}

func (s *Store) UpdateOntologyMetadata(ontologyID, name, description string) error {
	_, err := s.db.Exec(`UPDATE ontologies SET name=$2, description=$3, updated_at=$4 WHERE id=$1`, strings.TrimSpace(ontologyID), strings.TrimSpace(name), strings.TrimSpace(description), time.Now().UTC())
	return err
}

func (s *Store) ReplaceOntologyManifest(ontologyID string, manifest []byte, generatedBy string) error {
	_, err := s.db.Exec(`UPDATE ontologies SET manifest_json=$2, owner_user_id=CASE WHEN COALESCE(owner_user_id,'')='' THEN $3 ELSE owner_user_id END, updated_at=$4 WHERE id=$1`,
		strings.TrimSpace(ontologyID), manifest, strings.TrimSpace(generatedBy), time.Now().UTC())
	return err
}

func (s *Store) UpdateOntologyOwner(ontologyID, ownerType, ownerID string) error {
	_, err := s.db.Exec(`UPDATE ontologies SET owner_type=$2, owner_id=$3, owner_user_id=CASE WHEN $2='user' THEN $3 ELSE owner_user_id END, updated_at=$4 WHERE id=$1`, strings.TrimSpace(ontologyID), strings.TrimSpace(ownerType), strings.TrimSpace(ownerID), time.Now().UTC())
	return err
}

// DeleteOntology removes the ontology and everything that only exists because
// of it.
//
// The object rows are deleted here even though ontology_objects already
// declares ON DELETE CASCADE and the database was therefore already removing
// them. The statement should say what it means: these rows carry object
// paths, and on a regulated bucket a path is a patient identifier, so "delete
// this ontology" has to visibly mean the paths go too rather than resting on
// a constraint nobody reads. The in-memory store had no such constraint and
// did leak them, which is where the test for this lives.
func (s *Store) DeleteOntology(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM project_ontology_links WHERE ontology_id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM ontology_access WHERE ontology_id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM ontology_objects WHERE ontology_id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM ontologies WHERE id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	return tx.Commit()
}

// AppendOntologyScan records one photograph and prunes the oldest beyond
// ScanHistoryKept.
//
// Pruned on insert rather than by a job: a dataset rescanned by a cron keeps a
// row per run, and an unbounded table of manifests is the kind of slow leak
// that is only ever found by a disk alert.
func (s *Store) AppendOntologyScan(scan ontology.Scan) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(
		`INSERT INTO ontology_scans (id, ontology_id, manifest_json, generated_by, generated_at, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6)`,
		scan.ID, strings.TrimSpace(scan.OntologyID), []byte(scan.Manifest),
		strings.TrimSpace(scan.GeneratedBy), scan.GeneratedAt, scan.CreatedAt,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`DELETE FROM ontology_scans WHERE ontology_id=$1 AND id NOT IN (
			SELECT id FROM ontology_scans WHERE ontology_id=$1
			ORDER BY generated_at DESC, created_at DESC LIMIT $2
		)`,
		strings.TrimSpace(scan.OntologyID), ontology.ScanHistoryKept,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// ListOntologyScans returns the photographs, newest first.
func (s *Store) ListOntologyScans(ontologyID string) ([]ontology.Scan, error) {
	rows, err := s.db.Query(
		`SELECT id, ontology_id, manifest_json, generated_by, generated_at, created_at
		 FROM ontology_scans WHERE ontology_id=$1
		 ORDER BY generated_at DESC, created_at DESC`,
		strings.TrimSpace(ontologyID),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ontology.Scan{}
	for rows.Next() {
		var item ontology.Scan
		var manifest []byte
		if err := rows.Scan(&item.ID, &item.OntologyID, &manifest, &item.GeneratedBy, &item.GeneratedAt, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.Manifest = manifest
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ListOntologyAccess(ontologyID string) ([]ontology.Access, error) {
	rows, err := s.db.Query(`SELECT ontology_id, user_id, subject_type, subject_id, role, created_at, updated_at FROM ontology_access WHERE ontology_id=$1 ORDER BY subject_type, subject_id`, strings.TrimSpace(ontologyID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ontology.Access{}
	for rows.Next() {
		var item ontology.Access
		if err := rows.Scan(&item.OntologyID, &item.UserID, &item.SubjectType, &item.SubjectID, &item.Role, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetOntologyAccess(ontologyID, subjectType, subjectID string) (ontology.Access, bool, error) {
	var item ontology.Access
	err := s.db.QueryRow(`SELECT ontology_id, user_id, subject_type, subject_id, role, created_at, updated_at FROM ontology_access WHERE ontology_id=$1 AND subject_type=$2 AND subject_id=$3`, strings.TrimSpace(ontologyID), strings.TrimSpace(subjectType), strings.TrimSpace(subjectID)).Scan(&item.OntologyID, &item.UserID, &item.SubjectType, &item.SubjectID, &item.Role, &item.CreatedAt, &item.UpdatedAt)
	if err == sql.ErrNoRows {
		return ontology.Access{}, false, nil
	}
	return item, err == nil, err
}

func (s *Store) SetOntologyAccess(item ontology.Access) error {
	_, err := s.db.Exec(`INSERT INTO ontology_access (ontology_id,user_id,subject_type,subject_id,role,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (ontology_id,subject_type,subject_id) DO UPDATE SET role=EXCLUDED.role,updated_at=EXCLUDED.updated_at`, item.OntologyID, item.SubjectID, item.SubjectType, item.SubjectID, item.Role, item.CreatedAt, item.UpdatedAt)
	return err
}

func (s *Store) DeleteOntologyAccess(ontologyID, subjectType, subjectID string) error {
	_, err := s.db.Exec(`DELETE FROM ontology_access WHERE ontology_id=$1 AND subject_type=$2 AND subject_id=$3`, strings.TrimSpace(ontologyID), strings.TrimSpace(subjectType), strings.TrimSpace(subjectID))
	return err
}

// ReplaceOntologyObjects swaps a scan's file list for the new one in a single
// transaction: a rescan that failed halfway must leave the previous extract
// definitions resolvable, not a half-emptied table.
func (s *Store) ReplaceOntologyObjects(ontologyID string, objects []ontology.Object) error {
	id := strings.TrimSpace(ontologyID)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM ontology_objects WHERE ontology_id=$1`, id); err != nil {
		return err
	}
	statement, err := tx.Prepare(`INSERT INTO ontology_objects (ontology_id, path, subject_id, visit, modality, format, measurement_table, data_type, size_bytes) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (ontology_id, path) DO NOTHING`)
	if err != nil {
		return err
	}
	defer statement.Close()
	for _, object := range objects {
		if _, err := statement.Exec(id, object.Path, object.SubjectID, object.Visit, object.Modality, object.Format, object.Table, object.DataType, object.SizeBytes); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListOntologyObjects(ontologyID string, filter ontology.ObjectFilter) ([]ontology.Object, error) {
	query := `SELECT ontology_id, path, subject_id, visit, modality, format, measurement_table, data_type, size_bytes FROM ontology_objects WHERE ontology_id=$1`
	args := []any{strings.TrimSpace(ontologyID)}
	// An empty axis is "no constraint", never "nothing" - an extract named by
	// modality alone spans every subject that carries it.
	for _, axis := range []struct {
		column string
		values []string
	}{
		{"subject_id", filter.Subjects},
		{"modality", filter.Modalities},
		{"visit", filter.Visits},
		{"format", filter.Formats},
		{"measurement_table", filter.Tables},
	} {
		if len(axis.values) == 0 {
			continue
		}
		placeholders := make([]string, 0, len(axis.values))
		for _, value := range axis.values {
			args = append(args, value)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
		}
		query += fmt.Sprintf(" AND %s IN (%s)", axis.column, strings.Join(placeholders, ","))
	}
	// Le dossier a part : il ne resserre que les modalites qu'il nomme.
	//
	// Un IN simple viderait celles qui ne rangent aucun dossier, alors que
	// leur auteur les a cochees. La sous-requete dit quelles modalites
	// portent un des dossiers demandes ; les autres passent entieres, comme
	// une modalite dont on n'a coche aucun dossier.
	if len(filter.DataTypes) > 0 {
		placeholders := make([]string, 0, len(filter.DataTypes))
		for _, value := range filter.DataTypes {
			args = append(args, value)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
		}
		liste := strings.Join(placeholders, ",")
		query += fmt.Sprintf(
			" AND (data_type IN (%s) OR modality NOT IN (SELECT modality FROM ontology_objects WHERE ontology_id=$1 AND data_type IN (%s)))",
			liste, liste)
	}
	query += ` ORDER BY subject_id, visit, modality, path`
	if filter.Limit > 0 {
		args = append(args, filter.Limit)
		query += fmt.Sprintf(" LIMIT $%d", len(args))
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ontology.Object{}
	for rows.Next() {
		var item ontology.Object
		if err := rows.Scan(&item.OntologyID, &item.Path, &item.SubjectID, &item.Visit, &item.Modality, &item.Format, &item.Table, &item.DataType, &item.SizeBytes); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) CountOntologyObjects(ontologyID string) (int, error) {
	count := 0
	err := s.db.QueryRow(`SELECT COUNT(*) FROM ontology_objects WHERE ontology_id=$1`, strings.TrimSpace(ontologyID)).Scan(&count)
	return count, err
}

func (s *Store) ListDatasourcesByUser(userID string) ([]datasource.Datasource, error) {
	rows, err := s.db.Query(`SELECT id, owner_user_id, owner_type, owner_id, name, type, source, host, port, database_name, username, password_secret, ssl_mode, service_definition_id, image, dockerfile, system, status, pod_name, service_name, pvc_name, storage_size, hardware_tier, created_at, updated_at FROM datasources WHERE owner_user_id=$1 ORDER BY updated_at DESC`, strings.TrimSpace(userID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []datasource.Datasource{}
	for rows.Next() {
		var item datasource.Datasource
		if err := rows.Scan(&item.ID, &item.OwnerUserID, &item.OwnerType, &item.OwnerID, &item.Name, &item.Type, &item.Source, &item.Host, &item.Port, &item.Database, &item.Username, &item.PasswordSecret, &item.SSLMode, &item.ServiceDefinitionID, &item.Image, &item.Dockerfile, &item.System, &item.Status, &item.PodName, &item.ServiceName, &item.PVCName, &item.StorageSize, &item.HardwareTier, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ListAllDatasources() ([]datasource.Datasource, error) {
	rows, err := s.db.Query(`SELECT id, owner_user_id, owner_type, owner_id, name, type, source, host, port, database_name, username, password_secret, ssl_mode, service_definition_id, image, dockerfile, system, status, pod_name, service_name, pvc_name, storage_size, hardware_tier, created_at, updated_at FROM datasources ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []datasource.Datasource{}
	for rows.Next() {
		var item datasource.Datasource
		if err := rows.Scan(&item.ID, &item.OwnerUserID, &item.OwnerType, &item.OwnerID, &item.Name, &item.Type, &item.Source, &item.Host, &item.Port, &item.Database, &item.Username, &item.PasswordSecret, &item.SSLMode, &item.ServiceDefinitionID, &item.Image, &item.Dockerfile, &item.System, &item.Status, &item.PodName, &item.ServiceName, &item.PVCName, &item.StorageSize, &item.HardwareTier, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetDatasourceByID(id string) (datasource.Datasource, bool, error) {
	var item datasource.Datasource
	err := s.db.QueryRow(`SELECT id, owner_user_id, owner_type, owner_id, name, type, source, host, port, database_name, username, password_secret, ssl_mode, service_definition_id, image, dockerfile, system, status, pod_name, service_name, pvc_name, storage_size, hardware_tier, created_at, updated_at FROM datasources WHERE id=$1`, strings.TrimSpace(id)).Scan(
		&item.ID, &item.OwnerUserID, &item.OwnerType, &item.OwnerID, &item.Name, &item.Type, &item.Source, &item.Host, &item.Port, &item.Database, &item.Username, &item.PasswordSecret, &item.SSLMode, &item.ServiceDefinitionID, &item.Image, &item.Dockerfile, &item.System, &item.Status, &item.PodName, &item.ServiceName, &item.PVCName, &item.StorageSize, &item.HardwareTier, &item.CreatedAt, &item.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return datasource.Datasource{}, false, nil
	}
	if err != nil {
		return datasource.Datasource{}, false, err
	}
	return item, true, nil
}

func (s *Store) CreateDatasource(item datasource.Datasource) error {
	_, err := s.db.Exec(`INSERT INTO datasources (id, owner_user_id, owner_type, owner_id, name, type, source, host, port, database_name, username, password_secret, ssl_mode, service_definition_id, image, dockerfile, system, status, pod_name, service_name, pvc_name, storage_size, hardware_tier, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25)`,
		item.ID, item.OwnerUserID, item.OwnerType, item.OwnerID, item.Name, item.Type, item.Source, item.Host, item.Port, item.Database, item.Username, item.PasswordSecret, item.SSLMode, item.ServiceDefinitionID, item.Image, item.Dockerfile, item.System, item.Status, item.PodName, item.ServiceName, item.PVCName, item.StorageSize, item.HardwareTier, item.CreatedAt, item.UpdatedAt,
	)
	return err
}

func (s *Store) UpsertDatasource(item datasource.Datasource) error {
	_, err := s.db.Exec(`UPDATE datasources SET status=$2, updated_at=$3 WHERE id=$1`, item.ID, item.Status, time.Now().UTC())
	return err
}

func (s *Store) DeleteDatasource(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM project_datasources WHERE datasource_id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM datasources WHERE id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	return tx.Commit()
}

// ListAllRepositories returns every repository across users, for backup.
func (s *Store) ListAllRepositories() ([]repository.Repository, error) {
	rows, err := s.db.Query(`SELECT id, owner_user_id, name, url, default_ref, auth_secret_name, auth_type, git_author_name, git_author_email, reachable, validation_error, last_validated_at, created_at, updated_at, token_excess_scopes FROM repositories ORDER BY owner_user_id, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []repository.Repository{}
	for rows.Next() {
		var item repository.Repository
		var scopes string
		if err := rows.Scan(&item.ID, &item.OwnerUserID, &item.Name, &item.URL, &item.DefaultRef, &item.AuthSecretName, &item.AuthType, &item.GitAuthorName, &item.GitAuthorEmail, &item.Reachable, &item.ValidationError, &item.LastValidatedAt, &item.CreatedAt, &item.UpdatedAt, &scopes); err != nil {
			return nil, err
		}
		item.TokenExcessScopes = splitStoredScopes(scopes)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ListRepositoriesByUser(userID string) ([]repository.Repository, error) {
	rows, err := s.db.Query(`SELECT id, owner_user_id, name, url, default_ref, auth_secret_name, auth_type, git_author_name, git_author_email, reachable, validation_error, last_validated_at, created_at, updated_at, token_excess_scopes FROM repositories WHERE owner_user_id=$1 ORDER BY updated_at DESC`, strings.TrimSpace(userID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []repository.Repository{}
	for rows.Next() {
		var item repository.Repository
		var scopes string
		if err := rows.Scan(&item.ID, &item.OwnerUserID, &item.Name, &item.URL, &item.DefaultRef, &item.AuthSecretName, &item.AuthType, &item.GitAuthorName, &item.GitAuthorEmail, &item.Reachable, &item.ValidationError, &item.LastValidatedAt, &item.CreatedAt, &item.UpdatedAt, &scopes); err != nil {
			return nil, err
		}
		item.TokenExcessScopes = splitStoredScopes(scopes)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetRepositoryByID(id string) (repository.Repository, bool, error) {
	var item repository.Repository
	var storedScopes string
	err := s.db.QueryRow(`SELECT id, owner_user_id, name, url, default_ref, auth_secret_name, auth_type, git_author_name, git_author_email, reachable, validation_error, last_validated_at, created_at, updated_at, token_excess_scopes FROM repositories WHERE id=$1`, strings.TrimSpace(id)).Scan(
		&item.ID,
		&item.OwnerUserID,
		&item.Name,
		&item.URL,
		&item.DefaultRef,
		&item.AuthSecretName,
		&item.AuthType,
		&item.GitAuthorName,
		&item.GitAuthorEmail,
		&item.Reachable,
		&item.ValidationError,
		&item.LastValidatedAt,
		&item.CreatedAt,
		&item.UpdatedAt,
		&storedScopes,
	)
	if err == sql.ErrNoRows {
		return repository.Repository{}, false, nil
	}
	if err != nil {
		return repository.Repository{}, false, err
	}
	item.TokenExcessScopes = splitStoredScopes(storedScopes)
	return item, true, nil
}

func (s *Store) CreateRepository(item repository.Repository) error {
	_, err := s.db.Exec(`INSERT INTO repositories (id, owner_user_id, name, url, default_ref, auth_secret_name, auth_type, git_author_name, git_author_email, reachable, validation_error, last_validated_at, created_at, updated_at, token_excess_scopes) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		item.ID,
		item.OwnerUserID,
		item.Name,
		item.URL,
		item.DefaultRef,
		item.AuthSecretName,
		item.AuthType,
		item.GitAuthorName,
		item.GitAuthorEmail,
		item.Reachable,
		item.ValidationError,
		item.LastValidatedAt,
		item.CreatedAt,
		item.UpdatedAt,
		joinStoredScopes(item.TokenExcessScopes),
	)
	return err
}

func (s *Store) UpdateRepository(item repository.Repository) error {
	_, err := s.db.Exec(`UPDATE repositories SET name=$2, url=$3, default_ref=$4, auth_secret_name=$5, auth_type=$6, git_author_name=$7, git_author_email=$8, reachable=$9, validation_error=$10, last_validated_at=$11, updated_at=$12, token_excess_scopes=$13 WHERE id=$1`,
		item.ID,
		item.Name,
		item.URL,
		item.DefaultRef,
		item.AuthSecretName,
		item.AuthType,
		item.GitAuthorName,
		item.GitAuthorEmail,
		item.Reachable,
		item.ValidationError,
		item.LastValidatedAt,
		item.UpdatedAt,
		joinStoredScopes(item.TokenExcessScopes),
	)
	return err
}

func (s *Store) DeleteRepository(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM project_repositories WHERE repository_id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM repositories WHERE id=$1`, strings.TrimSpace(id)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AttachDataset(projectID, datasetID string) error {
	_, err := s.db.Exec(`INSERT INTO project_datasets (project_id, dataset_id, created_at) VALUES ($1,$2,$3) ON CONFLICT (project_id, dataset_id) DO NOTHING`, strings.TrimSpace(projectID), strings.TrimSpace(datasetID), time.Now().UTC())
	return err
}

func (s *Store) DetachDataset(projectID, datasetID string) error {
	_, err := s.db.Exec(`DELETE FROM project_datasets WHERE project_id=$1 AND dataset_id=$2`, strings.TrimSpace(projectID), strings.TrimSpace(datasetID))
	return err
}

func (s *Store) ListProjectDatasetIDs(projectID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT dataset_id FROM project_datasets WHERE project_id=$1 ORDER BY created_at ASC`, strings.TrimSpace(projectID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) AttachRepository(projectID, repositoryID string) error {
	_, err := s.db.Exec(`INSERT INTO project_repositories (project_id, repository_id, created_at) VALUES ($1,$2,$3) ON CONFLICT (project_id, repository_id) DO NOTHING`, strings.TrimSpace(projectID), strings.TrimSpace(repositoryID), time.Now().UTC())
	return err
}

func (s *Store) DetachRepository(projectID, repositoryID string) error {
	_, err := s.db.Exec(`DELETE FROM project_repositories WHERE project_id=$1 AND repository_id=$2`, strings.TrimSpace(projectID), strings.TrimSpace(repositoryID))
	return err
}

func (s *Store) ListProjectRepositoryIDs(projectID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT repository_id FROM project_repositories WHERE project_id=$1 ORDER BY created_at ASC`, strings.TrimSpace(projectID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) AttachDatasource(projectID, datasourceID string) error {
	_, err := s.db.Exec(`INSERT INTO project_datasources (project_id, datasource_id, created_at) VALUES ($1,$2,$3) ON CONFLICT (project_id, datasource_id) DO NOTHING`, strings.TrimSpace(projectID), strings.TrimSpace(datasourceID), time.Now().UTC())
	return err
}

func (s *Store) DetachDatasource(projectID, datasourceID string) error {
	_, err := s.db.Exec(`DELETE FROM project_datasources WHERE project_id=$1 AND datasource_id=$2`, strings.TrimSpace(projectID), strings.TrimSpace(datasourceID))
	return err
}

func (s *Store) ListProjectDatasourceIDs(projectID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT datasource_id FROM project_datasources WHERE project_id=$1 ORDER BY created_at ASC`, strings.TrimSpace(projectID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) GetProjectOntology(projectID string) (json.RawMessage, bool, error) {
	var raw []byte
	err := s.db.QueryRow(`SELECT manifest_json FROM project_ontologies WHERE project_id=$1`, strings.TrimSpace(projectID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(raw), true, nil
}

func (s *Store) UpsertProjectOntology(projectID, datasetID string, manifest json.RawMessage, generatedBy string) error {
	_, err := s.db.Exec(`
		INSERT INTO project_ontologies (project_id, dataset_id, manifest_json, generated_by, generated_at)
		VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (project_id) DO UPDATE SET
			dataset_id = EXCLUDED.dataset_id,
			manifest_json = EXCLUDED.manifest_json,
			generated_by = EXCLUDED.generated_by,
			generated_at = EXCLUDED.generated_at
	`, strings.TrimSpace(projectID), strings.TrimSpace(datasetID), []byte(manifest), strings.TrimSpace(generatedBy), time.Now().UTC())
	return err
}

func (s *Store) ListDatasourceProjectIDs(datasourceID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT project_id FROM project_datasources WHERE datasource_id=$1 ORDER BY created_at ASC`, strings.TrimSpace(datasourceID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) ListOntologyProjectIDs(ontologyID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT project_id FROM project_ontology_links WHERE ontology_id=$1 ORDER BY created_at ASC`, strings.TrimSpace(ontologyID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// collectIDs reads a single-column list, which four link tables all need.
func (s *Store) collectIDs(query string, arg string) ([]string, error) {
	rows, err := s.db.Query(query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SetDatasourceOwner hands a connector to somebody else, and touches nothing
// else: what it points at, its credentials and its history are what it is.
func (s *Store) SetDatasourceOwner(id, ownerType, ownerID string) error {
	result, err := s.db.Exec(
		`UPDATE datasources SET owner_type=$2, owner_id=$3, updated_at=NOW() WHERE id=$1`,
		strings.TrimSpace(id), strings.TrimSpace(ownerType), strings.TrimSpace(ownerID))
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err == nil && affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) AttachExtract(projectID, extractID string) error {
	_, err := s.db.Exec(`INSERT INTO project_extract_links (project_id, extract_id, created_at) VALUES ($1,$2,$3) ON CONFLICT (project_id, extract_id) DO NOTHING`, strings.TrimSpace(projectID), strings.TrimSpace(extractID), time.Now().UTC())
	return err
}

func (s *Store) DetachExtract(projectID, extractID string) error {
	_, err := s.db.Exec(`DELETE FROM project_extract_links WHERE project_id=$1 AND extract_id=$2`, strings.TrimSpace(projectID), strings.TrimSpace(extractID))
	return err
}

func (s *Store) ListProjectExtractIDs(projectID string) ([]string, error) {
	return s.collectIDs(`SELECT extract_id FROM project_extract_links WHERE project_id=$1 ORDER BY created_at ASC`, strings.TrimSpace(projectID))
}

func (s *Store) ListDatasetProjectIDs(datasetID string) ([]string, error) {
	return s.collectIDs(`SELECT project_id FROM project_datasets WHERE dataset_id=$1 ORDER BY created_at ASC`, strings.TrimSpace(datasetID))
}

func (s *Store) ListExtractProjectIDs(extractID string) ([]string, error) {
	return s.collectIDs(`SELECT project_id FROM project_extract_links WHERE extract_id=$1 ORDER BY created_at ASC`, strings.TrimSpace(extractID))
}

func (s *Store) AttachOntology(projectID, ontologyID string) error {
	_, err := s.db.Exec(`INSERT INTO project_ontology_links (project_id, ontology_id, created_at) VALUES ($1,$2,$3) ON CONFLICT (project_id, ontology_id) DO NOTHING`, strings.TrimSpace(projectID), strings.TrimSpace(ontologyID), time.Now().UTC())
	return err
}

func (s *Store) DetachOntology(projectID, ontologyID string) error {
	_, err := s.db.Exec(`DELETE FROM project_ontology_links WHERE project_id=$1 AND ontology_id=$2`, strings.TrimSpace(projectID), strings.TrimSpace(ontologyID))
	return err
}

func (s *Store) ListProjectOntologyIDs(projectID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT ontology_id FROM project_ontology_links WHERE project_id=$1 ORDER BY created_at ASC`, strings.TrimSpace(projectID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) GetUserPreference(userID, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRow(
		`SELECT value FROM user_preferences WHERE user_id=$1 AND key=$2`,
		strings.TrimSpace(userID),
		strings.TrimSpace(key),
	).Scan(&value)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

func (s *Store) SetUserPreference(userID, key, value string) error {
	_, err := s.db.Exec(`
		INSERT INTO user_preferences (user_id, key, value, updated_at)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (user_id, key) DO UPDATE SET
			value=EXCLUDED.value,
			updated_at=EXCLUDED.updated_at
	`,
		strings.TrimSpace(userID),
		strings.TrimSpace(key),
		strings.TrimSpace(value),
		time.Now().UTC(),
	)
	return err
}

// Platform settings: administrator overrides of the values an environment
// variable would otherwise pin until the next redeployment.

func (s *Store) GetSetting(key string) (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM platform_settings WHERE key=$1`, strings.TrimSpace(key)).Scan(&value)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

func (s *Store) SetSetting(key, value, actor string) error {
	key = strings.TrimSpace(key)
	value = strings.TrimSpace(value)
	if value == "" {
		// Clearing removes the override so the environment value applies again,
		// rather than pinning an empty string over it.
		_, err := s.db.Exec(`DELETE FROM platform_settings WHERE key=$1`, key)
		return err
	}
	_, err := s.db.Exec(
		`INSERT INTO platform_settings (key, value, updated_by, updated_at) VALUES ($1,$2,$3,$4)
		 ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_by=EXCLUDED.updated_by, updated_at=EXCLUDED.updated_at`,
		key, value, strings.TrimSpace(actor), time.Now().UTC(),
	)
	return err
}

func (s *Store) ListSettings() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM platform_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		out[key] = value
	}
	return out, rows.Err()
}

func (s *Store) GetRBACPolicy() (json.RawMessage, bool, error) {
	var raw []byte
	err := s.db.QueryRow(`SELECT policy_json FROM rbac_policy WHERE id=$1`, "default").Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(raw), true, nil
}

func (s *Store) SetRBACPolicy(policy json.RawMessage) error {
	now := time.Now().UTC()
	_, err := s.db.Exec(`
		INSERT INTO rbac_policy (id, policy_json, created_at, updated_at)
		VALUES ($1,$2,$3,$3)
		ON CONFLICT (id) DO UPDATE SET
			policy_json=EXCLUDED.policy_json,
			updated_at=EXCLUDED.updated_at
	`, "default", []byte(policy), now)
	return err
}

func (s *Store) ListBackupRuns() ([]backup.Run, error) {
	rows, err := s.db.Query(`SELECT id, status, created_by, bucket, prefix, object_key, report_json::text, error, started_at, ended_at FROM backup_runs ORDER BY started_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []backup.Run{}
	for rows.Next() {
		var item backup.Run
		var endedAt sql.NullTime
		if err := rows.Scan(&item.ID, &item.Status, &item.CreatedBy, &item.Bucket, &item.Prefix, &item.ObjectKey, &item.Report, &item.Error, &item.StartedAt, &endedAt); err != nil {
			return nil, err
		}
		if endedAt.Valid {
			item.EndedAt = &endedAt.Time
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetBackupRunByID(id string) (backup.Run, bool, error) {
	var item backup.Run
	var endedAt sql.NullTime
	err := s.db.QueryRow(`SELECT id, status, created_by, bucket, prefix, object_key, report_json::text, error, started_at, ended_at FROM backup_runs WHERE id=$1`, strings.TrimSpace(id)).
		Scan(&item.ID, &item.Status, &item.CreatedBy, &item.Bucket, &item.Prefix, &item.ObjectKey, &item.Report, &item.Error, &item.StartedAt, &endedAt)
	if err == sql.ErrNoRows {
		return backup.Run{}, false, nil
	}
	if err != nil {
		return backup.Run{}, false, err
	}
	if endedAt.Valid {
		item.EndedAt = &endedAt.Time
	}
	return item, true, nil
}

func (s *Store) CreateBackupRun(item backup.Run) error {
	report := strings.TrimSpace(item.Report)
	if report == "" {
		report = "{}"
	}
	_, err := s.db.Exec(`
		INSERT INTO backup_runs (id, status, created_by, bucket, prefix, object_key, report_json, error, started_at, ended_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10)
	`, item.ID, item.Status, item.CreatedBy, item.Bucket, item.Prefix, item.ObjectKey, report, item.Error, item.StartedAt, item.EndedAt)
	return err
}

func (s *Store) UpdateBackupRun(item backup.Run) error {
	report := strings.TrimSpace(item.Report)
	if report == "" {
		report = "{}"
	}
	_, err := s.db.Exec(`
		UPDATE backup_runs SET status=$2, object_key=$3, report_json=$4::jsonb, error=$5, ended_at=$6 WHERE id=$1
	`, item.ID, item.Status, item.ObjectKey, report, item.Error, item.EndedAt)
	return err
}

func marshalJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("null")
	}
	return b
}

func unmarshalStringSlice(raw []byte) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func unmarshalStringMap(raw []byte) map[string]string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var out map[string]string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func (s *Store) ListStorageEndpoints() ([]storageendpoint.Endpoint, error) {
	rows, err := s.db.Query(`SELECT id, name, provider, endpoint_url, region, classification, purpose, use_ssl, default_backup, default_dataset, secret_name, status, status_message, last_checked_at, created_by, created_at, updated_at FROM storage_endpoints ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []storageendpoint.Endpoint{}
	for rows.Next() {
		var item storageendpoint.Endpoint
		var lastChecked sql.NullTime
		if err := rows.Scan(&item.ID, &item.Name, &item.Provider, &item.EndpointURL, &item.Region, &item.Classification, &item.Purpose, &item.UseSSL, &item.DefaultBackup, &item.DefaultDataset, &item.SecretName, &item.Status, &item.StatusMessage, &lastChecked, &item.CreatedBy, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		if lastChecked.Valid {
			item.LastCheckedAt = lastChecked.Time
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetStorageEndpointByID(id string) (storageendpoint.Endpoint, bool, error) {
	var item storageendpoint.Endpoint
	var lastChecked sql.NullTime
	err := s.db.QueryRow(`SELECT id, name, provider, endpoint_url, region, classification, purpose, use_ssl, default_backup, default_dataset, secret_name, status, status_message, last_checked_at, created_by, created_at, updated_at FROM storage_endpoints WHERE id=$1`, strings.TrimSpace(id)).Scan(&item.ID, &item.Name, &item.Provider, &item.EndpointURL, &item.Region, &item.Classification, &item.Purpose, &item.UseSSL, &item.DefaultBackup, &item.DefaultDataset, &item.SecretName, &item.Status, &item.StatusMessage, &lastChecked, &item.CreatedBy, &item.CreatedAt, &item.UpdatedAt)
	if err == sql.ErrNoRows {
		return storageendpoint.Endpoint{}, false, nil
	}
	if err != nil {
		return storageendpoint.Endpoint{}, false, err
	}
	if lastChecked.Valid {
		item.LastCheckedAt = lastChecked.Time
	}
	return item, true, nil
}

func (s *Store) CreateStorageEndpoint(item storageendpoint.Endpoint) error {
	_, err := s.db.Exec(`INSERT INTO storage_endpoints (id, name, provider, endpoint_url, region, classification, purpose, use_ssl, default_backup, default_dataset, secret_name, status, status_message, last_checked_at, created_by, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, item.ID, item.Name, item.Provider, item.EndpointURL, item.Region, item.Classification, item.Purpose, item.UseSSL, item.DefaultBackup, item.DefaultDataset, item.SecretName, item.Status, item.StatusMessage, nullableTime(item.LastCheckedAt), item.CreatedBy, item.CreatedAt, item.UpdatedAt)
	return err
}

func (s *Store) UpdateStorageEndpoint(item storageendpoint.Endpoint) error {
	_, err := s.db.Exec(`UPDATE storage_endpoints SET name=$2, provider=$3, endpoint_url=$4, region=$5, classification=$6, purpose=$7, use_ssl=$8, default_backup=$9, default_dataset=$10, secret_name=$11, status=$12, status_message=$13, last_checked_at=$14, updated_at=$15 WHERE id=$1`, item.ID, item.Name, item.Provider, item.EndpointURL, item.Region, item.Classification, item.Purpose, item.UseSSL, item.DefaultBackup, item.DefaultDataset, item.SecretName, item.Status, item.StatusMessage, nullableTime(item.LastCheckedAt), time.Now().UTC())
	return err
}

func (s *Store) DeleteStorageEndpoint(id string) error {
	_, err := s.db.Exec(`DELETE FROM storage_endpoints WHERE id=$1`, strings.TrimSpace(id))
	return err
}

func nullableTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value
}

// --- project variables ------------------------------------------------------
//
// A project's settings, as opposed to a person's credentials. Encrypted at
// rest like a secret is, because people put connection strings in these
// whatever the screen says.

func (s *Store) ListProjectVariables(projectID string) ([]projectvar.Variable, error) {
	rows, err := s.db.Query(`SELECT project_id, name, value_encrypted, description, updated_by, created_at, updated_at
		FROM project_variables WHERE project_id=$1 ORDER BY name`, strings.TrimSpace(projectID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProjectVariables(rows)
}

func (s *Store) ListAllProjectVariables() ([]projectvar.Variable, error) {
	rows, err := s.db.Query(`SELECT project_id, name, value_encrypted, description, updated_by, created_at, updated_at
		FROM project_variables ORDER BY project_id, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProjectVariables(rows)
}

func scanProjectVariables(rows *sql.Rows) ([]projectvar.Variable, error) {
	out := []projectvar.Variable{}
	for rows.Next() {
		var item projectvar.Variable
		if err := rows.Scan(&item.ProjectID, &item.Name, &item.ValueEncrypted, &item.Description,
			&item.UpdatedBy, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetProjectVariable(projectID, name string) (projectvar.Variable, bool, error) {
	var item projectvar.Variable
	err := s.db.QueryRow(`SELECT project_id, name, value_encrypted, description, updated_by, created_at, updated_at
		FROM project_variables WHERE project_id=$1 AND name=$2`,
		strings.TrimSpace(projectID), strings.TrimSpace(name)).Scan(
		&item.ProjectID, &item.Name, &item.ValueEncrypted, &item.Description,
		&item.UpdatedBy, &item.CreatedAt, &item.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return projectvar.Variable{}, false, nil
	}
	if err != nil {
		return projectvar.Variable{}, false, err
	}
	return item, true, nil
}

func (s *Store) UpsertProjectVariable(item projectvar.Variable) error {
	_, err := s.db.Exec(`
		INSERT INTO project_variables (project_id, name, value_encrypted, description, updated_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (project_id, name) DO UPDATE SET
			value_encrypted=EXCLUDED.value_encrypted,
			description=EXCLUDED.description,
			updated_by=EXCLUDED.updated_by,
			updated_at=EXCLUDED.updated_at`,
		item.ProjectID, item.Name, item.ValueEncrypted, item.Description, item.UpdatedBy, item.CreatedAt, item.UpdatedAt)
	return err
}

func (s *Store) DeleteProjectVariable(projectID, name string) error {
	_, err := s.db.Exec(`DELETE FROM project_variables WHERE project_id=$1 AND name=$2`,
		strings.TrimSpace(projectID), strings.TrimSpace(name))
	return err
}

// Scopes are stored as one comma-separated string: a list of short strings
// nothing queries by, which is not worth a table of its own.
func splitStoredScopes(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	out := []string{}
	for _, scope := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(scope); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func joinStoredScopes(scopes []string) string { return strings.Join(scopes, ",") }

// ListDatasourceAccess reads the grants on one connector.
func (s *Store) ListDatasourceAccess(datasourceID string) ([]datasource.Access, error) {
	rows, err := s.db.Query(`SELECT datasource_id, subject_type, subject_id, role, created_at, updated_at FROM datasource_access WHERE datasource_id=$1 ORDER BY created_at`, strings.TrimSpace(datasourceID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []datasource.Access{}
	for rows.Next() {
		var item datasource.Access
		if err := rows.Scan(&item.DatasourceID, &item.SubjectType, &item.SubjectID, &item.Role, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetDatasourceAccess(datasourceID, subjectType, subjectID string) (datasource.Access, bool, error) {
	var item datasource.Access
	err := s.db.QueryRow(`SELECT datasource_id, subject_type, subject_id, role, created_at, updated_at FROM datasource_access WHERE datasource_id=$1 AND subject_type=$2 AND subject_id=$3`,
		strings.TrimSpace(datasourceID), strings.TrimSpace(subjectType), strings.TrimSpace(subjectID)).
		Scan(&item.DatasourceID, &item.SubjectType, &item.SubjectID, &item.Role, &item.CreatedAt, &item.UpdatedAt)
	if err == sql.ErrNoRows {
		return datasource.Access{}, false, nil
	}
	if err != nil {
		return datasource.Access{}, false, err
	}
	return item, true, nil
}

func (s *Store) SetDatasourceAccess(item datasource.Access) error {
	_, err := s.db.Exec(`INSERT INTO datasource_access (datasource_id, subject_type, subject_id, role, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (datasource_id, subject_type, subject_id) DO UPDATE SET role=EXCLUDED.role, updated_at=EXCLUDED.updated_at`,
		strings.TrimSpace(item.DatasourceID), strings.TrimSpace(item.SubjectType), strings.TrimSpace(item.SubjectID), strings.TrimSpace(item.Role), item.CreatedAt, item.UpdatedAt)
	return err
}

func (s *Store) DeleteDatasourceAccess(datasourceID, subjectType, subjectID string) error {
	_, err := s.db.Exec(`DELETE FROM datasource_access WHERE datasource_id=$1 AND subject_type=$2 AND subject_id=$3`,
		strings.TrimSpace(datasourceID), strings.TrimSpace(subjectType), strings.TrimSpace(subjectID))
	return err
}

// ListDatasourcesGrantedTo is what a subject may reach without owning it.
func (s *Store) ListDatasourcesGrantedTo(subjectType, subjectID string) ([]datasource.Datasource, error) {
	rows, err := s.db.Query(`SELECT d.id, d.owner_user_id, d.owner_type, d.owner_id, d.name, d.type, d.source, d.host, d.port, d.database_name, d.username, d.password_secret, d.ssl_mode, d.service_definition_id, d.image, d.dockerfile, d.system, d.status, d.pod_name, d.service_name, d.pvc_name, d.storage_size, d.hardware_tier, d.created_at, d.updated_at FROM datasources d JOIN datasource_access a ON a.datasource_id = d.id
		WHERE a.subject_type=$1 AND a.subject_id=$2 ORDER BY d.updated_at DESC`,
		strings.TrimSpace(subjectType), strings.TrimSpace(subjectID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []datasource.Datasource{}
	for rows.Next() {
		var item datasource.Datasource
		if err := rows.Scan(&item.ID, &item.OwnerUserID, &item.OwnerType, &item.OwnerID, &item.Name, &item.Type, &item.Source, &item.Host, &item.Port, &item.Database, &item.Username, &item.PasswordSecret, &item.SSLMode, &item.ServiceDefinitionID, &item.Image, &item.Dockerfile, &item.System, &item.Status, &item.PodName, &item.ServiceName, &item.PVCName, &item.StorageSize, &item.HardwareTier, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
