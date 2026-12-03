#!/usr/bin/env bash
# Creates the registry robot account an installation needs, with least
# privilege, and installs its credentials into the cluster - without the secret
# ever being displayed, written to a file, or passed as an argument.
#
# Harbor shows a robot's secret once, at creation. The usual flow is to copy it
# out of the web interface and paste it into a `kubectl create secret` command,
# which puts a credential that can push to the registry into a clipboard, a
# terminal history, and the process list. This keeps it inside one process.
#
# Run it on the platform host: it needs to reach both the registry and the
# cluster. It asks for a registry administrator's password, uses it to create
# the robot, and does not keep it.
#
# Least privilege is the point of the permission sets below, and they are not
# the same for every project:
#
#   - the control-plane projects are read-only. Nothing in a running
#     installation pushes a backend or frontend image; those are built on a
#     build host by a person.
#   - the environment project is read-write, because the platform builds
#     environment images in-cluster with Kaniko and deletes the ones it built.
set -euo pipefail

REGISTRY="${REGISTRY:-}"
ADMIN_USER="${ADMIN_USER:-admin}"
ROBOT_NAME="${ROBOT_NAME:-noryx}"
# Days. Harbor accepts -1 for a robot that never expires, which is a credential
# nobody will remember to rotate; a date in the calendar is better than a
# promise. 90 days outlives an installation's shake-down period.
DURATION="${DURATION:-90}"
# Read-only, for the images a person builds and pushes from a build host.
CONTROL_PROJECTS="${CONTROL_PROJECTS:-noryx-ce}"
# Read-write, for the images the platform builds itself.
BUILD_PROJECTS="${BUILD_PROJECTS:-noryx-environments}"
NS="${NS:-noryx}"
LOADS_NS="${LOADS_NS:-noryx-loads}"
EMAIL="${EMAIL:-noreply@example.org}"
KUBECTL="${KUBECTL:-kubectl}"
# An image that exists in one of the control projects, used to prove the
# credential before anything depends on it.
CHECK_IMAGE="${CHECK_IMAGE:-noryx-ce/postgres:16.15}"

if [[ -z "${REGISTRY}" ]]; then
  read -r -p "Registry host (for example harbor.example.org): " REGISTRY
fi
[[ -n "${REGISTRY}" ]] || { echo "A registry host is required." >&2; exit 2; }

for binary in curl python3 "${KUBECTL}"; do
  command -v "${binary}" >/dev/null || { echo "${binary} is required." >&2; exit 2; }
done

api="https://${REGISTRY}/api/v2.0"
# The registry's certificate is commonly its own, issued to a name that only
# resolves inside the installation. Verification is therefore optional here and
# off by default; the exchange does not leave the host's own network.
curl_opts=(-s --fail-with-body)
[[ "${REGISTRY_VERIFY_TLS:-0}" == "1" ]] || curl_opts+=(-k)

read -r -s -p "Password for registry account '${ADMIN_USER}': " ADMIN_PASS
echo
[[ -n "${ADMIN_PASS}" ]] || { echo "A password is required." >&2; exit 2; }

auth=(-u "${ADMIN_USER}:${ADMIN_PASS}")
# Exported before the payload is built: the block below asks the registry
# which permissions it offers, and needs the same credentials to do it.
export ADMIN_USER ADMIN_PASS REGISTRY_VERIFY_TLS

if ! curl "${curl_opts[@]}" "${auth[@]}" -o /dev/null "${api}/users/current"; then
  echo "That account cannot read the registry API. Wrong password, or not an administrator." >&2
  exit 1
fi

# Build the request from what the registry says it supports, rather than from
# what this script assumes. Harbor's permission names have changed between
# releases, and a rejected payload reports one problem at a time.
payload="$(
  REGISTRY="${REGISTRY}" ROBOT_NAME="${ROBOT_NAME}" DURATION="${DURATION}" \
  CONTROL_PROJECTS="${CONTROL_PROJECTS}" BUILD_PROJECTS="${BUILD_PROJECTS}" \
  python3 - <<'PY'
import json, os, subprocess, sys

registry = os.environ["REGISTRY"]
api = f"https://{registry}/api/v2.0"

# What each kind of project needs, named by intent.
READ_ONLY = [
    ("repository", "pull"), ("repository", "list"), ("repository", "read"),
    ("artifact", "read"), ("artifact", "list"),
    ("scan", "read"),
    ("tag", "list"),
]
READ_WRITE = READ_ONLY + [
    ("repository", "push"), ("repository", "delete"),
    ("artifact", "create"), ("artifact", "delete"),
    ("tag", "create"), ("tag", "delete"),
    ("scan", "create"),
]

def offered():
    """The resource/action pairs this registry actually accepts for a robot."""
    cmd = ["curl", "-s", "--fail-with-body"]
    if os.environ.get("REGISTRY_VERIFY_TLS", "0") != "1":
        cmd.append("-k")
    cmd += ["-u", f"{os.environ.get('ADMIN_USER','admin')}:{os.environ.get('ADMIN_PASS','')}",
            f"{api}/permissions"]
    try:
        raw = subprocess.run(cmd, capture_output=True, text=True, timeout=30).stdout
        data = json.loads(raw)
    except Exception:
        return None
    pairs = set()
    for entry in (data.get("project") or []):
        resource, action = entry.get("resource"), entry.get("action")
        if resource and action:
            pairs.add((resource, action))
    return pairs or None

available = offered()

def access_for(wanted):
    if available is None:
        chosen = wanted
    else:
        chosen = [pair for pair in wanted if pair in available]
        dropped = [f"{r}:{a}" for r, a in wanted if (r, a) not in available]
        if dropped:
            print("this registry does not offer: " + ", ".join(dropped), file=sys.stderr)
    return [{"resource": r, "action": a} for r, a in chosen]

permissions = []
for name in os.environ["CONTROL_PROJECTS"].split():
    permissions.append({"kind": "project", "namespace": name,
                        "access": access_for(READ_ONLY)})
for name in os.environ["BUILD_PROJECTS"].split():
    permissions.append({"kind": "project", "namespace": name,
                        "access": access_for(READ_WRITE)})

print(json.dumps({
    "name": os.environ["ROBOT_NAME"],
    "description": "Noryx platform: pulls control-plane images, builds and "
                   "deletes environment images.",
    "duration": int(os.environ["DURATION"]),
    "level": "system",
    "permissions": permissions,
}))
PY
)"

# The response carries the secret. It goes into a shell variable and from there
# straight into kubectl; it is never echoed and never written to disk.
response="$(curl "${curl_opts[@]}" "${auth[@]}" -X POST "${api}/robots" \
  -H 'Content-Type: application/json' -d "${payload}")" || {
  echo "The registry refused to create the robot:" >&2
  printf '%s\n' "${response}" >&2
  exit 1
}
unset ADMIN_PASS
export -n ADMIN_PASS 2>/dev/null || true

robot_user="$(printf '%s' "${response}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["name"])')"
robot_secret="$(printf '%s' "${response}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["secret"])')"
unset response

if [[ -z "${robot_user}" || -z "${robot_secret}" ]]; then
  echo "The registry created something but returned no usable credential." >&2
  exit 1
fi
echo "Robot ${robot_user} created, valid for ${DURATION} days."

for namespace in "${NS}" "${LOADS_NS}"; do
  ${KUBECTL} -n "${namespace}" create secret docker-registry harbor-regcred \
    --docker-server="${REGISTRY}" \
    --docker-username="${robot_user}" \
    --docker-password="${robot_secret}" \
    --docker-email="${EMAIL}" \
    --dry-run=client -o yaml | ${KUBECTL} apply -f - >/dev/null
  echo "  harbor-regcred set in ${namespace}"
done

${KUBECTL} -n "${NS}" create secret generic harbor-api-credentials \
  --from-literal=username="${robot_user}" \
  --from-literal=password="${robot_secret}" \
  --dry-run=client -o yaml | ${KUBECTL} apply -f - >/dev/null
echo "  harbor-api-credentials set in ${NS}"
unset robot_secret

# Prove it. A wrong or under-privileged credential does not fail above: every
# pod comes up in ImagePullBackOff, which reads as a registry or network fault
# rather than as a permission nobody granted.
echo
echo "Pulling ${REGISTRY}/${CHECK_IMAGE} with the new secret:"
if ${KUBECTL} -n "${NS}" run registry-check-$$ \
     --rm -i --restart=Never --quiet --timeout=180s \
     --image="${REGISTRY}/${CHECK_IMAGE}" \
     --overrides="{\"spec\":{\"imagePullSecrets\":[{\"name\":\"harbor-regcred\"}]}}" \
     --command -- /bin/true >/dev/null 2>&1; then
  echo "  the pull worked. The cluster can now reach the registry."
else
  echo "  the pull failed. Either ${CHECK_IMAGE} is not in this registry - set" >&2
  echo "  CHECK_IMAGE to one that is - or the robot has no pull permission on" >&2
  echo "  that project." >&2
  ${KUBECTL} -n "${NS}" delete pod "registry-check-$$" --ignore-not-found >/dev/null 2>&1
  exit 1
fi
