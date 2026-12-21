# Kubernetes compatibility and control-plane footprint

Which Kubernetes versions NoryxLab runs on, what it actually calls, and what it
reserves on the cluster.

Written because both questions arrive from a prospect's platform team before
anything else, and the answer was being reconstructed from the source each
time. The second question has a short answer that is worth stating first.

## What the platform reserves

The whole control plane — the platform, its database, its identity provider and
its default object store — **requests less than one CPU and 1.6 GiB of memory**.
These are the declared requests and limits in `deploy/k8s/base`, which is what
a cluster schedules against:

| Workload | CPU request | Memory request | CPU limit | Memory limit |
| --- | ---: | ---: | ---: | ---: |
| `noryx-backend` | 200m | 256 Mi | 2 | 2 Gi |
| `noryx-frontend` | 10m | 32 Mi | 200m | 128 Mi |
| `noryx-mail-bridge` | 10m | 32 Mi | 200m | 128 Mi |
| `postgres` | 250m | 512 Mi | 2 | 4 Gi |
| `keycloak` | 250m | 512 Mi | 2 | 2 Gi |
| `minio` | 100m | 256 Mi | 2 | 2 Gi |
| **Total** | **820m** | **1 600 Mi** | **8.4** | **10.25 Gi** |

NoryxLab's own code is the first three rows: **220m CPU and 320 MiB**. Postgres,
Keycloak and MinIO are replaceable by whatever the installation already runs —
an external database, the client's identity provider, the client's S3 — and
their rows then disappear from the cluster entirely.

Everything above that line is user work: workspaces, jobs, applications and
environment builds, sized by the hardware tiers the installation declares. The
platform does not take a share of it. A cluster bought for data science spends
its CPU on data science.

Enterprise adds no control-plane component. The operational bricks that ship
with it are optional and only installed where they are needed: Pulp (500m / 2 Gi
requested) for the closed-egress case, a conda cache (50m / 64 Mi), ntfy
(20m / 64 Mi).

## What the platform calls

There is **no `client-go` dependency**. The backend talks to the API server over
plain REST, and the surface is narrow and entirely GA:

| Path | Used for |
| --- | --- |
| `/api/v1` | pods, services, PVCs, configmaps, secrets, endpoints, pod logs |
| `/apis/apps/v1` | deployments |
| `/apis/batch/v1` | jobs and cronjobs |
| `/apis/longhorn.io/v1beta2` | storage headroom, **only** where Longhorn is the storage |

The shipped manifests add `networking.k8s.io/v1` (Ingress, NetworkPolicy) and
`rbac.authorization.k8s.io/v1`, plus `seccompProfile` in the pod security
contexts. Two objects in the k3s overlays are not Kubernetes at all —
`traefik.io/v1alpha1` and `helm.cattle.io/v1` — and the managed-cluster path
does not apply them; see
[INSTALLING_ON_A_MANAGED_CLUSTER.md](./INSTALLING_ON_A_MANAGED_CLUSTER.md).

Every one of those reached GA no later than **1.21** (`batch/v1` CronJob is the
last one in; `networking.k8s.io/v1` and `seccompProfile` landed in 1.19). None
of them has been removed or deprecated since. That is the floor the code sets.

## Versions

| Kubernetes | Status | Evidence |
| --- | --- | --- |
| 1.36, 1.37, 1.38 | Expected to work, **never run** | Two of the three branches upstream maintains. Nothing the platform calls was removed or changed since 1.30. No cluster has run them. |
| **1.35** | **Control plane verified on every commit** | CI applies the Community composition server-side to a `kindest/node:v1.35.0` cluster and waits for every rollout. Last green on 2026-12-20: postgres, MinIO, Keycloak, backend, frontend and the mail bridge all `Running`. |
| 1.31 – 1.34 | Expected to work, never run | Same API surface. Upstream no longer patches them. |
| **1.30** | **Proven in production** | Every NoryxLab installation runs k3s `v1.30.2+k3s2` — two clusters and a client sandbox. Upstream support for 1.30 ended on **2025-07-15**. |
| 1.21 – 1.29 | API-compatible, unverified | The code would call nothing that is missing. Nothing else has been checked. |
| ≤ 1.20 | Not supported | `batch/v1` CronJob is not GA. |

**What CI proves, and what it does not.** `scripts/ci/kind-smoke.sh` builds both
images, applies `deploy/k8s/ci` with `--server-side`, and fails the build unless
all five deployments roll out. So on 1.35, the manifests are admitted by a
current API server and the control plane starts and stays up. It stops there.
Kind runs one node with local-path storage and kindnet, so nothing that depends
on the cluster rather than on the manifests is exercised: no workspace, job or
application; no ReadWriteMany volume; no FUSE dataset mount; and **no
NetworkPolicy enforcement**, which kindnet accepts and ignores. Those are
precisely the four things
[INSTALLING_ON_A_MANAGED_CLUSTER.md](./INSTALLING_ON_A_MANAGED_CLUSTER.md) says
decide an installation.

**So the honest sentence is:** proven end to end on 1.30, control plane green on
1.35 every day, compatible by construction above that. A narrow GA-only API
surface is a good reason to expect a wide window; it is not a test.

**What closes the rest of the gap.** The validator
(`NoryxLab-EE/modules/platform-validator`) exercises the creation matrix,
workspaces, jobs, datasets and the regulated-data path against a live
installation. Pointing it at a current cluster with real RWX storage and an
enforcing CNI turns the top row from prediction into measurement.

## What is not a Kubernetes version question

Three things look like version compatibility and are not:

- **The Traefik CRD group.** Older installations declare routes under
  `containo.us`, current ones under `traefik.io`. That follows the Traefik
  version, not the Kubernetes version, and `EDGE_TLS_MODE=ingress` avoids the
  question entirely by rendering a standard Ingress.
- **NetworkPolicy enforcement.** Every cluster since 1.7 accepts the objects.
  Whether the CNI enforces them is a property of the CNI, it is silent when it
  does not, and it is the part the platform's regulated-data claims rest on.
- **ReadWriteMany and FUSE.** The project volume is RWX and datasets mount
  through a privileged FUSE DaemonSet. Both are properties of the storage and
  the node pool. Both are covered in the managed-cluster document, and both
  eliminate architectures rather than costing money.
