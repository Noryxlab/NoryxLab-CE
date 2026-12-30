#!/usr/bin/env bash
#
# Scans the images an installation actually runs, and says what is in them.
#
#   ./scripts/ops/scan-images.sh --running [namespace]   what the cluster runs
#   ./scripts/ops/scan-images.sh image:tag [image:tag…]   named images
#   ./scripts/ops/scan-images.sh --running --report out.md   write a report
#
# Why this exists, and why it is not the same as the scan in CI.
#
# CI builds an image and scans it on a fresh runner. That answers "is what we
# just built clean" and cannot answer "is what we are serving clean", because
# the two differ: a build host is long-lived, and a Docker layer is reused as
# long as its base digest and its command are unchanged. On 2026-12-30 the
# frontend served from a cluster carried 27 HIGH findings - openssl, libxml2,
# libexpat, busybox, every one already patched upstream - while CI was green,
# because CI rebuilt the apk-upgrade layer and the build host had not since
# October.
#
# It also scans what we do not build. Keycloak, PostgreSQL, MinIO and the
# dataservice images are mirrored, not compiled here, and nothing looked at
# them at all: the Keycloak the platform ran carried an unauthenticated
# account-takeover CVE for seven months, found by hand.
#
# Exit code: non-zero when a CRITICAL with a fix available is found. HIGH is
# reported and does not fail, because an installation that cannot deploy until
# every HIGH in a third-party base is cleared is an installation nobody
# upgrades - and the point is a list somebody works through, not a gate nobody
# can pass.
set -uo pipefail

TRIVY_IMAGE="${TRIVY_IMAGE:-aquasec/trivy:0.74.0}"
KUBECTL="${KUBECTL:-kubectl}"
CACHE="${TRIVY_CACHE:-$HOME/.cache/trivy}"
RAPPORT=""
IMAGES=()
NAMESPACE=""
RUNNING=0

while [ $# -gt 0 ]; do
  case "$1" in
    --running) RUNNING=1; shift
               case "${1:-}" in -*|"") ;; *) NAMESPACE="$1"; shift ;; esac ;;
    --report)  RAPPORT="${2:?--report needs a path}"; shift 2 ;;
    -h|--help) sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *)         IMAGES+=("$1"); shift ;;
  esac
done

if [ "$RUNNING" = "1" ]; then
  NAMESPACE="${NAMESPACE:-noryx}"
  echo "== images running in namespace $NAMESPACE ==" >&2
  # Every container of every pod, deduplicated. Pods rather than deployments:
  # a cronjob's init container is an image somebody has to answer for too, and
  # that is exactly the one that went stale through a Keycloak upgrade.
  mapfile -t decouvertes < <(
    $KUBECTL -n "$NAMESPACE" get pods \
      -o jsonpath='{range .items[*]}{range .spec.containers[*]}{.image}{"\n"}{end}{range .spec.initContainers[*]}{.image}{"\n"}{end}{end}' \
      2>/dev/null | sed '/^$/d' | sort -u
  )
  IMAGES+=("${decouvertes[@]}")
fi

if [ "${#IMAGES[@]}" -eq 0 ]; then
  echo "usage: $0 --running [namespace] | $0 image:tag [image:tag…]" >&2
  exit 2
fi

mkdir -p "$CACHE"
sortie=$(mktemp); trap 'rm -f "$sortie"' EXIT
echo "| Image | CRITICAL | HIGH | Fixable now |" > "$sortie"
echo "| --- | ---: | ---: | --- |" >> "$sortie"

critiques_corrigeables=0
for image in "${IMAGES[@]}"; do
  echo "  scanning $image" >&2
  # The image has to be local: the scanner runs in a container that does not
  # resolve a private registry's name. A pull that fails is reported as a
  # failure rather than counted as clean - an unscannable image is not a safe
  # one, and silence here is how a mirror stops being looked at.
  if ! docker image inspect "$image" >/dev/null 2>&1; then
    docker pull -q "$image" >/dev/null 2>&1 || {
      printf '| `%s` | ? | ? | **could not be pulled** |\n' "$image" >> "$sortie"
      continue
    }
  fi
  brut=$(docker run --rm -v /var/run/docker.sock:/var/run/docker.sock -v "$CACHE:/root/.cache/" \
         "$TRIVY_IMAGE" image --scanners vuln --severity CRITICAL,HIGH --quiet -f json "$image" 2>/dev/null)
  if [ -z "$brut" ]; then
    printf '| `%s` | ? | ? | **scan failed** |\n' "$image" >> "$sortie"
    continue
  fi
  ligne=$(printf '%s' "$brut" | python3 -c '
import json, sys
d = json.load(sys.stdin)
crit = haut = crit_fixable = 0
for r in d.get("Results") or []:
    for v in r.get("Vulnerabilities") or []:
        fixable = bool(v.get("FixedVersion"))
        if v["Severity"] == "CRITICAL":
            crit += 1
            crit_fixable += fixable
        else:
            haut += 1
print(f"{crit} {haut} {crit_fixable}")
')
  read -r c h cf <<< "$ligne"
  etat="—"
  [ "${cf:-0}" -gt 0 ] && etat="**$cf critical with a fix**"
  printf '| `%s` | %s | %s | %s |\n' "${image##*/}" "$c" "$h" "$etat" >> "$sortie"
  critiques_corrigeables=$((critiques_corrigeables + ${cf:-0}))
done

cat "$sortie"
if [ -n "$RAPPORT" ]; then
  {
    echo "# Image scan, $(date -u +%Y-%m-%d)"
    echo
    echo "Scanner: \`$TRIVY_IMAGE\`. HIGH is reported and does not fail; a"
    echo "CRITICAL with a fix available does."
    echo
    cat "$sortie"
  } > "$RAPPORT"
  echo "report written to $RAPPORT" >&2
fi

if [ "$critiques_corrigeables" -gt 0 ]; then
  echo >&2
  echo "$critiques_corrigeables critical vulnerability(ies) with a fix available" >&2
  exit 1
fi
