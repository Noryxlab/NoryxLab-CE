#!/usr/bin/env bash
# Builds and pushes the Community Edition control-plane images.
#
# Why this exists: until 2026-12-03 `docs/INSTALL_CE.md` said "build and push
# the selected CE backend, frontend and system workspace images under immutable
# tags" and gave no command, while the public mirror was seventy-three versions
# behind - the product is built and shipped as Enterprise, so nothing exercised
# the Community chain. An operator following the guide reached step 3 of 10 and
# had to infer the build arguments, the tags and the order. This is the one
# deviation a reader could not work around alone.
#
# It builds the two images an installation cannot start without. The workspace
# environment images are built by the platform itself, from
# `noryx-environment-rebuild.yaml`, once it is running - they are not a
# prerequisite and are not built here.
#
# Run this on a host with Docker and network access to the registry. There is
# no Docker on the administration workstation by design; see
# docs/INFRA_PREREQUISITES.md for the build host.
set -euo pipefail

REGISTRY="${REGISTRY:-}"
PROJECT="${PROJECT:-noryx-ce}"
VERSION="${VERSION:-}"
PLATFORM="${PLATFORM:-linux/amd64}"
PUSH="${PUSH:-1}"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

if [[ -z "${REGISTRY}" || -z "${VERSION}" ]]; then
  cat >&2 <<'USAGE'
Usage: REGISTRY=harbor.example.org VERSION=0.79.0 scripts/ops/build-ce-images.sh

  REGISTRY   registry host, without a scheme and without a project
  VERSION    the tag to build, which is stamped into both binaries
  PROJECT    registry project (default: noryx-ce)
  PLATFORM   build platform (default: linux/amd64)
  PUSH       0 to build locally without pushing (default: 1)

The version is immutable on purpose: it is compiled into the backend and
written into the frontend's /version.json, so a served platform can always be
asked which release it is. Do not use a moving tag - `validate-installation-
manifest.sh` rejects `:latest`, and that rejection is the reason.
USAGE
  exit 2
fi

case "${VERSION}" in
  latest|main|dev|'')
    echo "VERSION=${VERSION} is a moving tag; an installation must pin a release." >&2
    exit 2
    ;;
esac

backend_image="${REGISTRY}/${PROJECT}/noryx-backend:${VERSION}"
frontend_image="${REGISTRY}/${PROJECT}/noryx-frontend:ce-web-${VERSION}"

# The frontend tag carries its own prefix because the published Community
# mirror has always used `ce-web-`; keeping it means an operator comparing the
# registry with this script sees the same strings.

echo "==> backend  ${backend_image}"
# --pull, because the Dockerfiles pin a moving tag.
#
# nginx:1.29-alpine and golang:1.26.x are tags, not digests: the intent is "the
# current patch of that line". A build host is long-lived and reuses whatever
# it cached the first time, so a frontend built here carried Alpine packages
# from weeks earlier - 27 HIGH findings already patched upstream, with nothing
# in the build saying so.
docker build --pull \
  --platform "${PLATFORM}" \
  --build-arg "NORYX_VERSION=${VERSION}" \
  -t "${backend_image}" \
  -f "${REPO_ROOT}/backend/Dockerfile" \
  "${REPO_ROOT}/backend"

echo "==> frontend ${frontend_image}"
# APK_REFRESH busts the cache of the apk-upgrade layer once a day; see the
# comment on it in frontend/Dockerfile.
docker build --pull \
  --platform "${PLATFORM}" \
  --build-arg "NORYX_VERSION=${VERSION}" \
  --build-arg "APK_REFRESH=$(date -u +%Y-%m-%d)" \
  -t "${frontend_image}" \
  -f "${REPO_ROOT}/frontend/Dockerfile" \
  "${REPO_ROOT}/frontend"

if [[ "${PUSH}" != "1" ]]; then
  echo "PUSH=0: both images built locally, nothing pushed."
  exit 0
fi

docker push "${backend_image}"
docker push "${frontend_image}"

# Print the digests, not just the tags. A tag says what an operator asked for;
# a digest says what the cluster will actually run, and it is what belongs in
# the installation record.
echo
echo "Pushed. Record these digests with the installation:"
for image in "${backend_image}" "${frontend_image}"; do
  digest="$(docker inspect --format '{{index .RepoDigests 0}}' "${image}" 2>/dev/null || true)"
  printf '  %s\n' "${digest:-${image} (no digest reported)}"
done

cat <<NEXT

Set these in the private overlay (step 4 of docs/INSTALL_CE.md):
  noryx-api.yaml        image: ${backend_image}
  noryx-frontend.yaml   image: ${frontend_image}
  noryx-mail-bridge.yaml image: ${backend_image}
NEXT
