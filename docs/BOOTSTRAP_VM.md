# Bootstrap a Noryx CE host

This page prepares one machine to the point where the platform can be
installed on it. [Install NoryxLab Community Edition](INSTALL_CE.md) takes it
from there.

Everything below describes what the two running installations are actually
built on. Where this page once described something else, it was corrected on
2026-12-03 by installing from it and recording where it stopped.

## Before you start

Two machines exist outside this one and are not installed by this page:

- **Harbor**, the registry every platform and workload image is pulled from;
- **a build host with Docker**, which builds and pushes those images.

Neither belongs on the platform host. See
[infrastructure prerequisites](INFRA_PREREQUISITES.md).

## The host

| | |
| --- | --- |
| Operating system | Debian 12 (bookworm) |
| CPU | 8 vCPU |
| Memory | 32 GB |
| Disk | 300 GB SSD |
| Public DNS | one name resolving to this host, for example `datalab.example.org` |

Debian 12 is what every machine in both installations runs, and what the
Ansible roles are written against. They do not depend on anything
Debian-specific, so a close relative will work; nothing else has been tried.

Inbound ports: **22/tcp**, **80/tcp**, **443/tcp**. Port 80 is not optional
even if the platform only answers on HTTPS, because the certificate is issued
over an HTTP-01 challenge that arrives on it.

## The automation account

The Ansible roles connect as a dedicated account with passwordless sudo.

```bash
sudo bash scripts/vm/create-noryxops.sh /tmp/noryxops.pub
```

Check it before going further. This command failing is much easier to read here
than in the middle of a playbook:

```bash
ssh -i ~/.ssh/id_ed25519_noryxops noryxops@<host> 'sudo -n true && echo ok'
```

If `~/.ssh/config` has an alias for this host, make sure it does not force a
different key onto `noryxops` connections:

```sshconfig
Host noryxlab-master
  HostName <host>
  User stef
  IdentityFile ~/.ssh/id_ed25519_noryx_vm
  IdentitiesOnly yes

Host noryxlab-master-ops
  HostName <host>
  User noryxops
  IdentityFile ~/.ssh/id_ed25519_noryxops
  IdentitiesOnly yes
```

## Install the cluster with Ansible

This is the supported path, and it installs Kubernetes, Helm, Longhorn,
observability and the platform baseline in one run. Fill in the variables
first; `ansible/inventory/example-vars.yml` lists every one of them and why it
exists.

Ansible runs from a workstation, not from the host:

```bash
pipx install --include-deps ansible    # or: pip install --user ansible
ansible --version
```

Then:

```bash
cd ansible
cp inventory/hosts.ini inventory/my-cluster.ini   # set ansible_host
ansible-playbook -i inventory/my-cluster.ini playbooks/bootstrap-demo.yml \
  -e @/path/to/private/vars.yml --ask-vault-pass
```

Continue at [step 5 of the installation guide](INSTALL_CE.md#5-configure-dns-and-tls)
for DNS and TLS, which stay a site decision.

## Installing Kubernetes by hand

Only if the Ansible path cannot be used. It is the same work, and every step
below is a step a role already performs.

**Pin the version.** Piping the installer unpinned is how, on 2026-12-03, an
installation landed on Kubernetes v1.37.2 while both production platforms run
v1.30.2+k3s2 - seven minor versions ahead of anything this product has been
run against. The version also fixes which Traefik serves the platform's
routes, and the IngressRoute manifests are written for the one this release
bundles.

```bash
curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION=v1.30.2+k3s2 sh -
sudo k3s kubectl get nodes
```

**Then make the cluster reachable by tools other than `kubectl`.** k3s writes
its configuration somewhere only its own `kubectl` looks, so Helm - and later
anything else that talks to the API - reports `Kubernetes cluster unreachable`
against a cluster that is running perfectly:

```bash
install -d -m 0700 ~/.kube
sudo install -o "$USER" -g "$(id -gn)" -m 0600 /etc/rancher/k3s/k3s.yaml ~/.kube/config
echo 'export KUBECONFIG=~/.kube/config' >> ~/.bashrc
export KUBECONFIG=~/.kube/config
kubectl get nodes
```

**Install Longhorn.** The only storage class k3s provides is `local-path`,
which is ReadWriteOnce; project and profile volumes need ReadWriteMany and
would otherwise sit pending forever.

```bash
helm repo add longhorn https://charts.longhorn.io && helm repo update
helm install longhorn longhorn/longhorn \
  --namespace longhorn-system --create-namespace \
  --version 1.11.1 \
  --set defaultSettings.defaultReplicaCount=1 \
  --set persistence.defaultClassReplicaCount=1
kubectl -n longhorn-system rollout status deploy/longhorn-driver-deployer --timeout=5m
kubectl get sc
```

Longhorn's chart marks its class as default. If `local-path` is still marked
default as well, the cluster has two defaults and which one a volume gets is
not a decision anyone made:

```bash
kubectl patch storageclass local-path \
  -p '{"metadata":{"annotations":{"storageclass.kubernetes.io/is-default-class":"false"}}}'
```

Longhorn's own requirements are checked by its chart, but `nfs-common` is not
among them and ReadWriteMany volumes are served over NFS. Without it the
volume mounts fail on the node, not in Longhorn:

```bash
sudo apt-get install -y open-iscsi nfs-common
```

## Enable TLS

The resolver the platform's routes ask for does not exist until this is
applied. Edit the contact address first.

```bash
kubectl apply -f deploy/k8s/infra/traefik/letsencrypt-helmchartconfig.yaml
kubectl -n kube-system rollout status deploy/traefik --timeout=5m
```

Requirements, both of which fail silently:

- the public name resolves to this host's public address;
- the router forwards TCP 80 **and** 443 to it.

A missing resolver is not an error Traefik reports. It answers in TLS with its
own self-signed certificate while ACME fails in the background, so the only
symptom is a browser warning.

## Notes

- Harbor stays external.
- MinIO starts in-cluster and can be moved out later.
- The `common` role installs the host's baseline - `git`, `jq`, `rsync`,
  `python3-pip`, `open-iscsi`, `nfs-common` - and the `helm` role installs
  Helm. The scripts under `scripts/vm/` are for the Harbor and build hosts and
  do not touch this one. Installing by hand means installing those yourself:
  `git` is needed to clone the repository and `helm` is a hard dependency of
  `scripts/ops/install-s3-csi.sh`, which stops on its ninth line without it.
