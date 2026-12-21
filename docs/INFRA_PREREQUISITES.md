# Infrastructure Prerequisites (Preamble)

Noryx CE bootstrap depends on two external VMs:

- `harbor` VM: private container registry
- `dockerbuild` VM: image build and push runner

Without these two VMs, control-plane image pulls (`noryx-backend`, `noryx-frontend`) will fail in Kubernetes.

For a cluster the platform does not install - EKS, GKE, AKS or any other
managed Kubernetes - the prerequisites are different and are listed in
[installing on a managed cluster](INSTALLING_ON_A_MANAGED_CLUSTER.md): a
ReadWriteMany storage class, node pools that can run a FUSE DaemonSet, an
enforced NetworkPolicy implementation, and S3-compatible object storage.

Which Kubernetes versions are proven and which are only predicted, and what the
control plane reserves on any of them, are in
[Kubernetes compatibility and control-plane footprint](KUBERNETES_COMPATIBILITY.md).

## Any OCI registry, not only Harbor

The platform resolves the digest a tag points at through the **standard
registry API** (`/v2/.../manifests/...`, including the bearer token flow), so
ECR, Artifact Registry, ACR, GitLab's registry and Harbor are all equivalent
for the part that matters: a run records the digest that actually executed,
and the pod runs that digest.

Three things remain specific to Harbor, because the registry standard does not
cover them. They degrade; nothing fails:

- the **size** of an environment image, shown in the catalogue;
- **vulnerability counts**, which Harbor produces by scanning with Trivy on
  push;
- **deleting** an environment image built by the platform.

Image builds themselves are registry-agnostic: they run Kaniko in the cluster
and push wherever the credentials point.

## In-cluster storage baseline

Noryx CE bootstrap installs Longhorn CSI for workspace PVCs. It is installed by
the Ansible `longhorn` role and **not** by k3s: a cluster that has only been
through `get.k3s.io` has `local-path`, which is ReadWriteOnce, and project
volumes will sit pending on it. Longhorn is therefore a prerequisite of the
first workspace, not of the first pod, and the installation guide reaches it at
step 2 whether or not it has been installed.

Node prerequisites (handled by Ansible `common` + `longhorn` roles):

- `open-iscsi` package
- `iscsid` service enabled
- `nfs-common` package, because ReadWriteMany volumes are served over NFS -
  without it the mount fails on the node, with nothing wrong in Longhorn
- sufficient local disk capacity for workspace volumes

One default storage class, not two. Longhorn's chart marks its own class
default without unmarking `local-path`, which leaves the cluster with two and
the choice to the API server. Unmark `local-path` after installing Longhorn.

## Platform host

The machine the platform runs on. Sized and installed by
[bootstrap a host](BOOTSTRAP_VM.md); what matters here is the toolchain,
because the installation guide uses all of it:

- `git`, to clone this repository at the pinned tag;
- `helm`, a hard dependency of `scripts/ops/install-s3-csi.sh` - it exits on
  its ninth line without it;
- `jq`, `rsync`, `python3-pip`, for the operational scripts;
- `kubectl` with a readable kubeconfig, which k3s does not provide to anything
  but its own bundled `kubectl`: copy `/etc/rancher/k3s/k3s.yaml` and export
  `KUBECONFIG`, or Helm reports `Kubernetes cluster unreachable` against a
  cluster that is running.

The Ansible `common` and `helm` roles install all of it. This list existed only
for the Harbor and build hosts until 2026-12-03, which is why an operator
following the guide by hand met `helm: not found` at step 2 of 10.

**No Docker on this host.** Images are built on the build host below. The
installation guide used to check `docker version` here; nothing needed it.

## Required baseline

### Harbor VM

- hostname/IP reachable from k3s node
- Harbor registry installed and running
- project created: `noryx-ce` (private recommended)
- project created: `noryx-environments` (private recommended)
- robot account with `repository:pull` and `repository:push`
- tooling baseline: `jq`, `rsync`, `python3`
- mirrored essential images available in project:
  - `noryx-backend`
  - `noryx-frontend`
  - `postgres`
  - `keycloak`
  - `minio`
- mirrored environment base images available in project `noryx-environments`:
  - `noryx-jupyter`
  - `noryx-vscode`
  - `noryx-rstudio`

### Dockerbuild VM

This is where `scripts/ops/build-ce-images.sh` runs.

- Docker installed and running
- a clone of this repository at the pinned tag
- network access to Harbor
- DNS/hosts resolution for Harbor hostname (for example `harbor.example.local`)
- credentials to push in `noryx-ce` project
- tooling baseline: `jq`, `rsync`, `python3`

## Quick setup scripts

Use provided scripts on each VM:

- `scripts/vm/install-harbor-vm.sh`
- `scripts/vm/install-dockerbuild-vm.sh`
- `scripts/ops/sync-images-to-harbor.sh` (run from dockerbuild after `docker login harbor.example.local`)

These scripts install required tooling for automation/debug:

- `jq` for JSON/API inspection
- `rsync` for fast repo sync to build hosts
- `python3` for lightweight operational scripts
- run sync for both catalogs:
  - `./scripts/ops/sync-images-to-harbor.sh`
  - `CATALOG_FILE=deploy/images/environments-images.txt ./scripts/ops/sync-images-to-harbor.sh`

## Kubernetes node alignment

The k3s node must be able to:

- resolve Harbor hostname
- trust Harbor TLS (or temporary `insecure_skip_verify` in lab mode)
- pull with `imagePullSecrets` (`harbor-regcred`)

If using split namespaces (`noryx-ce` + `noryx-loads`):

- create `harbor-regcred` in both namespaces
- builds/workspaces run in `noryx-loads`, so missing secret there breaks runtime launches
- ensure the cluster CNI enforces Kubernetes NetworkPolicy for user workload isolation

Workload isolation is documented in `docs/WORKLOAD_NETWORK_ISOLATION.md`.

## DNS note for in-cluster Kaniko builds

Kaniko build pods resolve registry hostnames using cluster DNS (CoreDNS), not host `/etc/hosts`.

If Harbor is exposed as `harbor.example.local`, add it to CoreDNS NodeHosts:

- `CHANGE_ME harbor.example.local`

Otherwise build jobs can fail with `lookup harbor.example.local on 10.43.0.10:53: no such host`.
