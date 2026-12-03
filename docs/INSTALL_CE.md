# Install NoryxLab Community Edition

This guide takes a new Kubernetes installation to a usable Community Edition
baseline: OIDC login, projects, datasets, workspaces, jobs and applications.
It is intentionally explicit about the infrastructure an operator owns.

It does **not** install Enterprise capabilities such as the governance matrix,
advanced audit, controlled egress, backup operations or regulated-data
workflows. Those are not hidden in CE manifests and cannot be enabled with a
configuration switch.

## Two paths, and which one to take

This repository ships an Ansible installer, and it is the supported path. It
performs steps 2 to 7 below - the toolchain, Kubernetes, Helm, Longhorn,
observability, the manifests, the secrets and the identity realm - in one run:

```bash
cd ansible
ansible-playbook -i inventory/my-cluster.ini playbooks/bootstrap-demo.yml \
  -e @/path/to/private/vars.yml --ask-vault-pass
```

Start at [bootstrap a host](BOOTSTRAP_VM.md), fill in
`ansible/inventory/example-vars.yml`, and come back here at
[step 3](#3-prepare-the-registry-and-runtime-images) to build the images and at
[step 5](#5-configure-dns-and-tls) for DNS and TLS. Those two are the steps no
automation can own: one needs a registry login, the other needs DNS.

The rest of this page is the same installation performed by hand. Read it when
the automated path has to be adapted to an existing cluster, when a step has to
be audited, or when something has gone wrong and the question is which piece.
Every manual step below corresponds to a role, and the roles are the tested
version.

Until 2026-12-03 this page did not mention Ansible at all, so the manual path
was the published one - and the roles turned out to supply exactly what reading
the page left an operator to discover: Helm, the kubeconfig, Longhorn, and the
realm.

## 0. Choose the installation boundary

Before running a command, decide and record these values. They become the
installation contract and belong in a private operations repository, not in a
fork of this public repository.

| Decision | Example | Why it matters |
| --- | --- | --- |
| Public URL | `https://datalab.example.org` | OIDC redirect URIs, ingress and TLS use the same hostname. |
| Edge TLS mode | Traefik or an external proxy | Only one component terminates TLS. |
| Registry | `harbor.example.org` | Every platform and workload image is pulled from it. |
| Storage class | `longhorn` | Project and user-profile volumes require ReadWriteMany support. |
| S3 endpoint | MinIO or external S3 | Datasets mount directly; they are not copied to workspace disks. |
| OIDC provider | Keycloak realm `noryx` | It is the source of users and sessions. |
| Workload namespace | `noryx-loads` | User workloads stay separate from the control plane. |

The base manifests use `noryx` for the control plane and `noryx-loads` for
workloads. Keep those names unless every manifest, secret and operational
command is changed together.

## 1. Pin the source version

Install from a tagged release or an explicit commit, never an unrecorded copy
of `main`.

```bash
git clone https://github.com/Noryxlab/NoryxLab-CE.git
cd NoryxLab-CE
git checkout <release-tag-or-approved-commit>
git rev-parse HEAD
```

Keep the resulting SHA with the installation configuration. It is the answer
to "which manifests produced this cluster?".

## 2. Verify the cluster before installing Noryx

Run these checks from the administration workstation. The account needs to
create namespaced resources, RBAC objects, CRDs already supplied by the
cluster ingress, and secrets in both Noryx namespaces.

```bash
kubectl get nodes
kubectl get storageclass
kubectl auth can-i create deployments --namespace noryx
kubectl auth can-i create deployments --namespace noryx-loads
kubectl auth can-i create secrets --namespace noryx
kubectl auth can-i create secrets --namespace noryx-loads
helm version
git --version
```

`helm` and `git` are checked here because the installation does not get much
further without them, and a fresh k3s host has neither. Helm is not a
convenience: `install-s3-csi.sh`, three paragraphs below, stops on its ninth
line with `helm: not found`. The Ansible `common` and `helm` roles install both.

There is deliberately no `docker version` in this list. Nothing on the platform
host builds images - that happens on the build host, see
[step 3](#3-prepare-the-registry-and-runtime-images) - and this page asked for
a Docker that was never needed and was never installed.

Also confirm there is exactly one default storage class, and that it is the one
you intend:

```bash
kubectl get storageclass
```

Two classes marked default is a state Kubernetes accepts and nobody chose: the
volume goes to whichever the API server picks. A fresh k3s cluster has
`local-path`, which is **ReadWriteOnce**; project and profile volumes are
`ReadWriteMany` and will sit pending on it forever. Longhorn's chart marks its
own class default without unmarking `local-path`, so installing it produces
exactly that ambiguity - clear it with:

```bash
kubectl patch storageclass local-path \
  -p '{"metadata":{"annotations":{"storageclass.kubernetes.io/is-default-class":"false"}}}'
```

Install the S3 CSI driver before the first dataset is mounted:

```bash
./scripts/ops/install-s3-csi.sh
kubectl get csidriver ru.yandex.s3.csi
```

See [infrastructure prerequisites](INFRA_PREREQUISITES.md) for the Harbor,
build host, DNS and CoreDNS requirements.

## 3. Prepare the registry and runtime images

The cluster must pull from a registry it can resolve and trust. Create these
projects in Harbor before deployment:

- `noryx-ce` for control-plane images;
- `noryx-environments` for Jupyter, VS Code and RStudio images;
- `noryx-dataservices` if internal data services will be offered.

Mirror the runtime images from a trusted build host. The catalog targets use
`harbor.example.local`; copy and edit the catalog in the private installation
repository before running the command.

The catalog pins the NoryxLab public mirror for the MinIO release used by CE.
This avoids relying on upstream anonymous registry access during a new
installation. It is an unchanged upstream MinIO image, not a Noryx image; its
origin, digest and maintenance policy are documented in
[Image mirrors](IMAGE_MIRRORS.md).

```bash
docker login "$HARBOR_HOST"
CATALOG_FILE=/path/to/installation/essential-images.txt \
  ./scripts/ops/sync-images-to-harbor.sh
```

Then build and push the two control-plane images. Run this on the build host;
it needs Docker and a registry login, which is why it is not part of the
Ansible run.

```bash
REGISTRY="$HARBOR_HOST" VERSION=<release-tag> \
  ./scripts/ops/build-ce-images.sh
```

The version is compiled into the backend binary and written into the
frontend's `/version.json`, so a running platform can always be asked which
release it is. Moving tags are refused: `validate-installation-manifest.sh` at
step 4 rejects `:latest`, and that rejection is the reason.

The script prints the digests it pushed. Record them with the installation -
a tag says what was asked for, a digest says what the cluster runs.

The workspace environment images are **not** built here. The platform builds
them itself once it is running, from `noryx-environment-rebuild.yaml`. What
must agree is the release set: `noryx-backend`, `noryx-frontend`,
`NORYX_PROJECT_FILES_IMAGE` and each workspace IDE all refer to one approved
set, and `scripts/ops/check-environment-image-tags.py` checks that they do.

Note on the public mirror: the `noryx-ce` images published on the NoryxLab
registry lag behind, because the product is built and shipped as Enterprise and
nothing exercised the Community chain. Build from the tag you pinned at step 1
rather than pulling a published Community image, and check the tag you get.

Create the registry secrets in both namespaces after they exist. The script
prompts for the robot's password instead of taking it as an argument, which
keeps a long-lived registry credential out of the shell history and out of the
process list, and it proves the credential by pulling an image before anything
depends on it:

```bash
kubectl create namespace noryx --dry-run=client -o yaml | kubectl apply -f -
kubectl create namespace noryx-loads --dry-run=client -o yaml | kubectl apply -f -

# Creates the robot and installs its credentials in one go. Asks for a registry
# administrator's password; the robot's own secret is never displayed.
REGISTRY="$HARBOR_HOST" ROBOT_NAME=noryx \
  ./scripts/ops/provision-registry-robot.sh
```

Where the robot already exists, `./scripts/ops/set-registry-credentials.sh`
installs its credentials without creating anything.

Two secrets, with different jobs. `harbor-regcred` is what the kubelet pulls
with and what the in-cluster image builds push with, so it is needed in both
namespaces. `harbor-api-credentials` is what the backend reads the registry API
with: image sizes, digests, vulnerability counts, and deleting an environment
image the platform itself built.

The robot therefore needs **pull** on the control-plane and environment
projects, and **push and delete** on the environment project. Harbor prefixes
system robot accounts with `robot$`, and that prefix is part of the username.

Where the credentials are placed by something else - an external secret
manager, or a platform team that owns the registry - set
`harbor_credentials_managed_externally: true` for the Ansible path. The role
then verifies the secrets are present instead of creating them, and stops if
they are not.

For a production registry, mount its CA certificate as the optional
`harbor-ca` secret and set `NORYX_HARBOR_INSECURE_SKIP_VERIFY=false`. Do not
keep the repository's lab default of skipping registry TLS verification.

## 4. Create a private installation overlay

Do not edit and commit the public `deploy/k8s/base` directory. Create a private
Kustomize overlay or equivalent rendered-manifest pipeline which imports the
base and replaces installation-specific values. Store credentials in a secret
manager or an ignored environment file, never in Git.

At a minimum, replace every value in this table before the first apply:

| File in the CE base | Values that must be installation-specific |
| --- | --- |
| `secrets.yaml` | PostgreSQL, Keycloak and MinIO passwords; `NORYX_SECRETS_MASTER_KEY` |
| `noryx-api.yaml` | Registry hostname and image tags, OIDC issuer, bootstrap admin, workspace and project-files images, registry TLS mode |
| `noryx-frontend.yaml` | OIDC URL, frontend client ID, documentation and status links, frontend image tag, the config checksum annotation |
| `keycloak.yaml` | Keycloak hostname and image tag |
| `noryx-api-ingressroute.yaml` | Public hostname and the TLS strategy |
| `noryx-backup-cronjobs.yaml` | Backup, PostgreSQL and Keycloak image placeholders |
| `noryx-environment-rebuild.yaml` | Registry destinations for every system environment |
| `noryx-mail-bridge.yaml` | Backend image tag; never leave it on `latest` |
| `postgres.yaml` | Image tag only. The cluster directory is detected at start-up and must not be pinned - see below |

**Why `PGDATA` is not in that table.** The container discovers where its
cluster lives: an existing one is used wherever it already is, and only an
empty volume gets a fresh cluster, in a `pgdata` subdirectory. Setting it
yourself is how a database gets lost. The two production installations disagree
on this - one has its cluster at the volume root, the other in the
subdirectory - and a manifest pinning either value silently ran `initdb` beside
a perfectly good database on the other. The subdirectory also happens to be
mandatory on Longhorn, whose formatted volume root contains `lost+found`, which
`initdb` refuses.

**Changing `config.js` does not restart the console.** nginx serves it from
disk and the ConfigMap is mounted with `subPath`, which never receives updates
in Kubernetes. The pod template carries a
`noryx.io/config-checksum` annotation for exactly this: give it any value that
changes when the configuration does, and the apply rolls the pods. Leave it
alone and the console keeps serving the previous configuration until something
unrelated restarts it - the apply still reports the ConfigMap as configured,
and every health check still passes. If you have changed the configuration
without changing the annotation:

```bash
kubectl -n noryx rollout restart deployment/noryx-frontend
```

Also note that `oidc.url` and the backend's `NORYX_OIDC_ISSUER_URL` must name
the same issuer, because the backend accepts exactly one. Both are written as
the platform domain so a single substitution covers them.

**The mail bridge needs no secret to start.** `noryx-mail-bridge` reads
`NORYX_MAIL_RELAY_URL` and `NORYX_MAIL_TOKEN` from an optional secret. An
installation that sends no mail leaves it absent; the bridge starts, accepts
SMTP and refuses to forward, so Keycloak's invitations fail where the error is
visible instead of the pod failing to start. To enable it:

```bash
kubectl -n noryx create secret generic noryx-mail-bridge \
  --from-literal=NORYX_MAIL_RELAY_URL='https://...' \
  --from-literal=NORYX_MAIL_TOKEN='...'
```

Generate a different random value for every password and at least 32 random
bytes for `NORYX_SECRETS_MASTER_KEY`. This master key decrypts project secrets:
back it up in an access-controlled vault before users create secrets.

Render the complete installation manifest and stop if repository defaults
remain:

```bash
kubectl kustomize /path/to/private/ce-overlay > rendered-noryx-ce.yaml
./scripts/ops/validate-installation-manifest.sh rendered-noryx-ce.yaml
kubectl apply --dry-run=server -f rendered-noryx-ce.yaml
```

The validation deliberately rejects `example.local`, `change-me`, placeholder
backup images and `:latest`. A rendered manifest that fails this step is not
ready to apply.

## 5. Configure DNS and TLS

The public hostname must resolve to the ingress or external edge before OIDC
and TLS are configured. Expose these paths through the same hostname:

- `/` for the console;
- `/auth` for Keycloak;
- `/api` and `/swagger` for the API;
- `/workspaces` and `/apps` for authenticated workload proxies;
- `/healthz` for the deployment smoke test.

Choose one TLS owner:

- **Traefik:** configure the certificate resolver used by
  `noryx-api-ingressroute.yaml` and let Traefik terminate TLS. The route asks
  for a resolver named `le`, and nothing creates it. On the Traefik k3s
  bundles, it is declared through a `HelmChartConfig` - arguments added to the
  deployment are discarded on the next chart reconciliation:

  ```bash
  # edit the contact address first
  kubectl apply -f deploy/k8s/infra/traefik/letsencrypt-helmchartconfig.yaml
  kubectl -n kube-system rollout status deploy/traefik --timeout=5m
  ```

  A missing resolver is silent. Traefik answers in TLS with its own
  self-signed certificate while ACME fails in the background, so the symptom
  is a browser warning rather than an entry in any log.

  Two things make the issuance fail in ways that look like something else.
  **Port 80 must reach Traefik**, because the HTTP-01 challenge arrives on it -
  behind an edge proxy, the challenge path needs an ACL on the HTTP frontend as
  well as the HTTPS one. And **do not restart Traefik while a validation is in
  flight**: the authority gets a 503, the attempt is spent, and Let's Encrypt
  rate-limits the retries. Reload the IngressRoute instead.
- **External edge:** terminate TLS at HAProxy, Nginx or another edge and pass
  HTTP to Traefik. Do not leave Traefik configured as a second, competing TLS
endpoint.

The public certificate must cover the hostname used in the frontend OIDC
configuration and the backend `NORYX_OIDC_ISSUER_URL`.

## 6. Apply and wait for the control plane

Apply only the rendered manifest validated in the previous step:

```bash
kubectl apply --server-side --force-conflicts -f rendered-noryx-ce.yaml

kubectl -n noryx rollout status deployment/postgres --timeout=10m
kubectl -n noryx rollout status deployment/keycloak --timeout=10m
kubectl -n noryx rollout status deployment/noryx-backend --timeout=10m
kubectl -n noryx rollout status deployment/noryx-frontend --timeout=10m
kubectl -n noryx get pods
kubectl -n noryx-loads get pods
```

`Running` only proves that containers started. It does not prove OIDC, the
frontend configuration, the certificate or registered routes work.

## 7. Bootstrap and harden identity

After Keycloak is ready, create the realm and the first platform administrator.
Pass the passwords from the private secret store; do not paste them into shell
history or documentation.

```bash
NS=noryx \
ADMIN_USER=admin \
ADMIN_PASS='<keycloak-admin-password>' \
BOOTSTRAP_USER='<platform-admin>' \
BOOTSTRAP_PASS='<platform-admin-password>' \
BOOTSTRAP_EMAIL='admin@example.org' \
PUBLIC_DOMAIN="$NORYX_DOMAIN" \
./scripts/keycloak/bootstrap-realm.sh

NS=noryx ./scripts/keycloak/harden-realm.sh
```

`PUBLIC_DOMAIN` is required and has no default. It builds the redirect URIs of
the client people log in through, and a wildcard on a public client would hand
an authorization code to any address an attacker names.

The script creates **two** clients, and the distinction is worth knowing
because getting it wrong produces two failures that look nothing alike:

- `noryx-frontend` is what a person logs in through. Public, standard flow,
  redirect URIs on your hostname. Without it, Keycloak answers
  *"We are sorry... Client not found."* and nobody can open a session.
- `noryx-api` exists only to be an audience. The backend checks that the token
  it receives was issued for it. The script adds an audience mapper to
  `noryx-frontend` for exactly this; without the mapper, the login succeeds and
  every API call returns 401 a second later, which is far harder to read.

Until 2026-12-03 the script created only `noryx-api`, so an installation built
by following this page produced a platform nobody could log into - visible only
at the last step, after the images, the cluster, the storage, the registry and
the certificate.

The hardening script enables brute-force protection, a password policy and
removes the direct login flow from the API audience client. Run it **after**
the realm bootstrap, never before: it closes the flows the contract and seed
scripts use. See [Keycloak setup](KEYCLOAK_SETUP.md) for its operational
details and token test.

## 8. Run the deployment smoke test

The smoke test checks the served frontend and backend versions, TLS, OIDC
discovery, API behaviour and the registered surfaces. Run it through the same
edge users will reach.

```bash
BASE_URL="https://${NORYX_DOMAIN}" \
EXPECT_EDITION=community \
NAMESPACE=noryx \
./scripts/ops/smoke_deployment.sh
```

If the edge is not directly reachable from the administration workstation,
set `SMOKE_RESOLVE_IP` to test the edge IP while preserving the hostname and
SNI. Do not use `SMOKE_INSECURE=1` for a public deployment; it disables the
certificate verification the smoke test is supposed to prove.

## 9. Validate the first user journey

Log in as the bootstrap administrator and verify the workflow in this order:

1. Create a project.
2. Register a small non-sensitive S3 dataset and attach it to the project.
3. Attach a test Git repository.
4. Launch one workspace with a system environment.
5. Confirm the workspace opens and the project dataset appears under
   `/datasets`.
6. Stop the workspace, launch one job, and read its logs.
7. Publish a minimal application and confirm that its access rule is enforced.

This test proves more than a pod status: project RBAC, registry pulls, S3 CSI,
OIDC proxying and workload routing all participate in the journey.

## 10. Operate after day one

- Record the deployment commit, image digests, domain, registry and storage
  decisions in the private operations repository.
- Run the smoke test after every deployment.
- Use `kubectl diff -f rendered-noryx-ce.yaml` before an update, then apply the
  same rendered manifest used for review.
- Review [workload network isolation](WORKLOAD_NETWORK_ISOLATION.md) before
  granting broad outbound access from workloads.
- Configure and rehearse backup and recovery before calling the platform
  production-ready. A dataset bucket has its own backup responsibility; a
  platform metadata backup is not a copy of a terabyte of S3 objects.

## Troubleshooting and follow-up documents

- [Infrastructure prerequisites](INFRA_PREREQUISITES.md)
- [Image security and Harbor mirroring](IMAGE_SECURITY.md)
- [Keycloak setup](KEYCLOAK_SETUP.md)
- [Workspace troubleshooting](WORKSPACE_TROUBLESHOOTING.md)
- [Direct S3 dataset mounts](S3_DATASET_MOUNTS.md)
- [Observability](OBSERVABILITY.md)
- [Recovery](RECOVERY.md)
- [API contract](API.md)

When reporting an installation failure, include the CE commit SHA, the
rendered-manifest validation output, the smoke-test output and the affected pod
logs. Do not include passwords, bearer tokens, S3 credentials or dataset paths.
