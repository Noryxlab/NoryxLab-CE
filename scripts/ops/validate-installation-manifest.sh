#!/usr/bin/env bash
# Refuse a rendered installation manifest that still contains repository
# defaults. Applying it would create pods that cannot pull images, authenticate
# users, or run the scheduled maintenance jobs.
set -euo pipefail

manifest=${1:-}
if [ -z "$manifest" ] || [ ! -f "$manifest" ]; then
  echo "usage: $0 <rendered-manifest.yaml>" >&2
  exit 2
fi

patterns=(
  'harbor\.example\.local'
  'datalab\.example\.local'
  'auth\.example\.local'
  'CHANGE_ME'
  'KEYCLOAK_IMAGE_PLACEHOLDER'
  'POSTGRES_IMAGE_PLACEHOLDER'
  'BACKUP_IMAGE_PLACEHOLDER'
  'change-me'
  ':latest([[:space:]]|$)'
)

matches=""
for pattern in "${patterns[@]}"; do
  found=$(grep -nE "$pattern" "$manifest" || true)
  [ -z "$found" ] || matches="${matches}${found}"$'\n'
done

if [ -n "$matches" ]; then
  echo "[ERROR] rendered manifest still contains installation defaults:" >&2
  printf '%s' "$matches" >&2
  echo "[ERROR] replace the values in your private installation overlay before applying it." >&2
  exit 1
fi

# A namespace the rendering missed.
#
# The manifests name `noryx`, and every path that installs them rewrites it -
# but only in the shapes each path happens to know. `namespace: noryx` is
# obvious. `kubernetes.io/metadata.name: noryx`, three times inside a network
# policy, is a label selector that does not begin with `name:`, so one
# substitution matched it and the other did not. An installation in
# `noryx-sandbox` resolved those three selectors to nothing, the default-deny
# stood alone, and no application was reachable from outside - while the proxy
# answered "starting" for every one of them.
#
# So the rendered file is checked for the name itself rather than for a list of
# shapes: whatever the next shape turns out to be, it is caught here.
if [ -n "${EXPECT_NAMESPACE:-}" ] && [ "${EXPECT_NAMESPACE}" != "noryx" ]; then
  stale=$(grep -nE '(namespace: noryx|kubernetes\.io/metadata\.name: noryx|\.noryx\.svc\.cluster\.local)[[:space:]]*$' "$manifest" || true)
  if [ -n "$stale" ]; then
    echo "[ERROR] this installation runs in ${EXPECT_NAMESPACE}, and the manifest still names noryx:" >&2
    printf '%s\n' "$stale" >&2
    echo "[ERROR] a selector naming a namespace that does not exist matches nothing, and a default-deny then stands alone." >&2
    exit 1
  fi
  echo "[OK] no reference to the noryx namespace survives in a ${EXPECT_NAMESPACE} installation"
fi

echo "[OK] rendered manifest has no known repository defaults"
