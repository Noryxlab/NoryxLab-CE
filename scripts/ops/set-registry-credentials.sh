#!/usr/bin/env bash
# Creates the two registry secrets a platform installation needs, reading the
# robot account's password from a prompt rather than from the command line.
#
# The installation guide used to show `kubectl create secret docker-registry`
# with `--docker-password=` inline, which puts a long-lived registry credential
# in the shell history of whoever installed the platform. This asks instead.
#
#   harbor-regcred          the kubelet pulls with it, and the in-cluster image
#                           builds push with it
#   harbor-api-credentials  the backend reads the registry API with it: image
#                           sizes, digests, vulnerability counts, and deleting
#                           an environment image the platform built
#
# Both are created in the platform namespace; the pull secret is also created
# in the workload namespace, because workspaces and builds run there and a
# secret missing on that side fails only at launch time.
set -euo pipefail

NS="${NS:-noryx}"
LOADS_NS="${LOADS_NS:-noryx-loads}"
REGISTRY="${REGISTRY:-}"
ROBOT="${ROBOT:-}"
EMAIL="${EMAIL:-noreply@example.org}"
KUBECTL="${KUBECTL:-kubectl}"

if [[ -z "${REGISTRY}" ]]; then
  read -r -p "Registry host (for example harbor.example.org): " REGISTRY
fi
if [[ -z "${ROBOT}" ]]; then
  echo "Robot account name, exactly as the registry issued it - Harbor prefixes"
  echo "system robots with 'robot\$', and the prefix is part of the username."
  read -r -p "Robot account: " ROBOT
fi

# -s so it is not echoed, and never passed as an argument: an argument is
# visible in the process list of every other user on the machine.
read -r -s -p "Robot secret: " ROBOT_SECRET
echo

if [[ -z "${REGISTRY}" || -z "${ROBOT}" || -z "${ROBOT_SECRET}" ]]; then
  echo "Registry, robot account and secret are all required." >&2
  exit 2
fi

for namespace in "${NS}" "${LOADS_NS}"; do
  ${KUBECTL} -n "${namespace}" create secret docker-registry harbor-regcred \
    --docker-server="${REGISTRY}" \
    --docker-username="${ROBOT}" \
    --docker-password="${ROBOT_SECRET}" \
    --docker-email="${EMAIL}" \
    --dry-run=client -o yaml | ${KUBECTL} apply -f - >/dev/null
  echo "harbor-regcred set in ${namespace}"
done

${KUBECTL} -n "${NS}" create secret generic harbor-api-credentials \
  --from-literal=username="${ROBOT}" \
  --from-literal=password="${ROBOT_SECRET}" \
  --dry-run=client -o yaml | ${KUBECTL} apply -f - >/dev/null
echo "harbor-api-credentials set in ${NS}"

unset ROBOT_SECRET

# Prove the credential works before anything depends on it. A wrong robot
# secret does not fail here: every pod comes up in ImagePullBackOff, which
# reads as a registry or network fault rather than as a bad password.
echo
echo "Checking the credential against ${REGISTRY}:"
if ${KUBECTL} -n "${NS}" run registry-check-$$ \
     --rm -i --restart=Never --quiet \
     --image="${REGISTRY}/${CHECK_PROJECT:-noryx-ce}/${CHECK_IMAGE:-postgres:16.15}" \
     --overrides="{\"spec\":{\"imagePullSecrets\":[{\"name\":\"harbor-regcred\"}]}}" \
     --command -- /bin/true 2>/dev/null; then
  echo "  a pod pulled an image with this secret."
else
  echo "  could not pull with this secret. Set CHECK_PROJECT and CHECK_IMAGE to" >&2
  echo "  an image that exists in your registry, or check the robot's pull" >&2
  echo "  permission on that project." >&2
  exit 1
fi
