#!/usr/bin/env bash
#
# Post-deployment smoke test.
#
# `kubectl rollout status` says the containers started. It says nothing about
# whether the platform works, and this week it said "successfully rolled out"
# four times over a build in which every Enterprise route was dead: they fell
# through to the application shell and answered 200 with HTML.
#
# So each check below exists because something it covers actually shipped
# broken. None of them is a general health check; they are the specific
# questions whose wrong answers reached production.
#
#   ./scripts/ops/smoke_deployment.sh https://datalab.example.local
#
# Options via environment:
#   EXPECT_VERSION           fail unless the API reports this backend version
#   EXPECT_FRONTEND_VERSION  fail unless /version.json reports this one
#   EXPECT_EDITION           "community" or "enterprise"
#   NAMESPACE                Kubernetes namespace, for the log checks
#   SMOKE_RESOLVE_IP         edge IP to use while preserving the public host/SNI
#   SKIP_CLUSTER             set to 1 to run the HTTP checks only
#   SMOKE_INSECURE           set to 1 to accept an unverified certificate
set -uo pipefail

BASE=${1:-${BASE_URL:-}}
NAMESPACE=${NAMESPACE:-noryx}
EXPECT_VERSION=${EXPECT_VERSION:-}
EXPECT_FRONTEND_VERSION=${EXPECT_FRONTEND_VERSION:-}
EXPECT_EDITION=${EXPECT_EDITION:-}
SKIP_CLUSTER=${SKIP_CLUSTER:-0}
SMOKE_INSECURE=${SMOKE_INSECURE:-0}
SMOKE_RESOLVE_IP=${SMOKE_RESOLVE_IP:-}

# The certificate is verified by default.
#
# Every probe here used to pass -k, so the smoke proved a TLS connection was
# possible and nothing about whether it was trustworthy: an expired chain, or
# one issued for another name, would have gone through green. That is a
# production outage this check exists to see coming.
#
# SMOKE_INSECURE=1 remains for installations with a private CA, and says so in
# the output rather than passing silently.
CURL_TLS=""
if [ "$SMOKE_INSECURE" = "1" ]; then
  CURL_TLS="-k"
fi

if [ -z "$BASE" ]; then
  echo "usage: $0 <base-url>   (or set BASE_URL)" >&2
  exit 2
fi
BASE=${BASE%/}
SMOKE_HOST=${BASE#https://}
SMOKE_HOST=${SMOKE_HOST#http://}
SMOKE_HOST=${SMOKE_HOST%%/*}
SMOKE_HOST=${SMOKE_HOST%%:*}
# A string rather than an array, for the same reason CURL_TLS is one: under
# `set -u`, bash 3.2 - which is what macOS ships - treats an empty array
# expansion as an unbound variable and kills the script. bash 4.4 and later do
# not, so this breaks only on a developer's laptop and never on the Linux host
# that runs it after a deployment.
CURL_RESOLVE=""
if [ -n "$SMOKE_RESOLVE_IP" ]; then
  CURL_RESOLVE="--resolve ${SMOKE_HOST}:443:${SMOKE_RESOLVE_IP}"
fi

failures=0
fail() { printf '  FAIL  %s\n' "$1" >&2; failures=$((failures + 1)); }
pass() { printf '  ok    %s\n' "$1"; }

# status METHOD PATH -> HTTP code
status() {
  curl -s ${CURL_RESOLVE} ${CURL_TLS} -o /dev/null -w '%{http_code}' --max-time 20 -X "$1" "${BASE}$2"
}
# content_type PATH -> content type
content_type() {
  curl -s ${CURL_RESOLVE} ${CURL_TLS} -o /dev/null -w '%{content_type}' --max-time 20 "${BASE}$1"
}
body() {
  curl -s ${CURL_RESOLVE} ${CURL_TLS} --max-time 20 "${BASE}$1"
}

echo "Deployment smoke: ${BASE}"
if [ "$SMOKE_INSECURE" = "1" ]; then
  printf '  note  certificate verification is disabled (SMOKE_INSECURE=1)\n'
fi

# 0. Wait for the edge to settle before judging anything.
#
#    This runs seconds after a rollout, while the load balancer can still be
#    routing to a terminating pod. The first version waited only for the root
#    page and only for that check, so everything after it passed by accident of
#    wall-clock ordering - and it reported a 502 on a platform that was healthy
#    a minute later.
#
#    Two consecutive successes, because a single one can catch the moment
#    between two endpoint updates. Nothing below runs until this settles, so a
#    failure means the deployment, not the timing.
settle=0
consecutive=0
while [ "$consecutive" -lt 2 ] && [ "$settle" -lt 30 ]; do
  if [ "$(status GET /)" = "200" ] && [ "$(status GET /config.js)" = "200" ]; then
    consecutive=$((consecutive + 1))
  else
    consecutive=0
  fi
  [ "$consecutive" -lt 2 ] && { settle=$((settle + 1)); sleep 5; }
done
if [ "$consecutive" -lt 2 ]; then
  fail "the platform never answered steadily within $((settle * 5))s; the checks below describe a moving target"
fi

# 1. The edge answers at all, over TLS. An EE deployment once switched Traefik
#    to plain HTTP while HAProxy was doing passthrough, and every page 404ed.
#
#    Measured once. A failure message that re-probes reports a different
#    moment from the one that failed, which is how a check contradicts itself.
root_code=$(status GET /)
if [ "$root_code" = "200" ]; then
  pass "the application is served$([ "$settle" -gt 0 ] && printf ' (after %ss)' "$((settle * 5))")"
else
  fail "the application is not served (HTTP ${root_code})"
fi

# 2. Identity provider discovery. Authentication breaking is invisible from a
#    rollout: the pods are perfectly healthy and nobody can log in.
if [ "$(status GET /auth/realms/noryx/.well-known/openid-configuration)" = "200" ]; then
  pass "identity provider discovery answers"
else
  fail "identity provider discovery does not answer"
fi

# 3. The version actually deployed. A tag can move with no image behind it, and
#    a rollout that times out leaves the previous version serving happily.
version_body=$(body /api/v1/version)
reported_version=$(printf '%s' "$version_body" | sed -n 's/.*"backendVersion":"\([^"]*\)".*/\1/p')
reported_edition=$(printf '%s' "$version_body" | sed -n 's/.*"edition":"\([^"]*\)".*/\1/p')
if [ -z "$reported_version" ]; then
  fail "the version endpoint did not answer with a version"
else
  if [ -n "$EXPECT_VERSION" ] && [ "$reported_version" != "$EXPECT_VERSION" ]; then
    fail "serving ${reported_version}, expected ${EXPECT_VERSION}"
  else
    pass "serving ${reported_version} (${reported_edition:-unknown edition})"
  fi
fi
if [ -n "$EXPECT_EDITION" ] && [ "$reported_edition" != "$EXPECT_EDITION" ]; then
  fail "edition is ${reported_edition:-unset}, expected ${EXPECT_EDITION}"
fi

# 3b. The interface actually served. The backend version says nothing about it:
#     a frontend tag pointing at an older image serves a stale interface while
#     every backend check passes.
frontend_version=$(printf '%s' "$(body /version.json)" | sed -n 's/.*"version"[: ]*"\([^"]*\)".*/\1/p')
if [ -z "$frontend_version" ]; then
  fail "the interface does not report a version"
elif [ -n "$EXPECT_FRONTEND_VERSION" ] && [ "$frontend_version" != "$EXPECT_FRONTEND_VERSION" ]; then
  fail "the interface is ${frontend_version}, expected ${EXPECT_FRONTEND_VERSION}"
else
  pass "the interface is ${frontend_version}"
fi

# 3c. How long the certificate has left.
#
#     Traefik renews from ACME at roughly thirty days remaining, so this is not
#     asking anyone to renew: it reports when renewal has stopped working. A
#     certificate with three weeks left has already missed one, and that miss
#     is the moment worth seeing - not the outage a fortnight later.
if command -v openssl >/dev/null 2>&1; then
  host=${SMOKE_HOST}
  connect_host=${SMOKE_RESOLVE_IP:-$host}
  # A cluster can resolve its public name to an edge it cannot hairpin through.
  # Do not let that optional expiry report block the whole deployment forever.
  # `timeout` is GNU and absent on macOS, where its absence made the whole
  # pipeline fail and this check degrade to a note - on the one certificate it
  # exists to watch. Used when present, skipped when not, because a bounded
  # wait is worth having and a silent skip is not.
  bounded=""
  command -v timeout >/dev/null 2>&1 && bounded="timeout 15"
  not_after=$(echo | $bounded openssl s_client -servername "$host" -connect "${connect_host}:443" 2>/dev/null |
    openssl x509 -noout -enddate 2>/dev/null | cut -d= -f2)
  if [ -z "$not_after" ]; then
    printf '  note  could not read the certificate expiry\n'
  else
    expiry_epoch=$(date -d "$not_after" +%s 2>/dev/null || date -j -f '%b %d %T %Y %Z' "$not_after" +%s 2>/dev/null)
    if [ -n "$expiry_epoch" ]; then
      days_left=$(( (expiry_epoch - $(date +%s)) / 86400 ))
      if [ "$days_left" -le 7 ]; then
        fail "the certificate expires in ${days_left} day(s) and has not renewed"
      elif [ "$days_left" -le 21 ]; then
        fail "the certificate expires in ${days_left} day(s): it has missed its renewal window"
      else
        pass "the certificate is valid for ${days_left} more day(s)"
      fi
    fi
  fi
fi

# 4. An unknown API path must answer as an API. When it returned the home page
#    with 200, a missing route was indistinguishable from a working one, which
#    is what hid the Enterprise routes for a whole release.
unknown_type=$(content_type /api/v1/this-endpoint-does-not-exist)
case "$unknown_type" in
  application/json*) pass "an unknown API path answers as an API" ;;
  *) fail "an unknown API path answers ${unknown_type:-nothing}, not JSON" ;;
esac

# 5. Naming yourself in a header is not an identity. This was open, and any
#    caller able to reach the backend could act as any user.
bypass=$(curl -s ${CURL_RESOLVE} ${CURL_TLS} -o /dev/null -w '%{http_code}' --max-time 20 \
  -H 'X-Noryx-User: smoke-test-probe' "${BASE}/api/v1/projects")
if [ "$bypass" = "401" ]; then
  pass "the user header alone does not authenticate"
else
  fail "the user header answered HTTP ${bypass}; it must be refused"
fi

# 6. Enterprise routes. 401 means registered and guarded; 404 means the edition
#    does not ship them. Anything else - and especially HTML - means they are
#    wired nowhere and falling through.
if [ "$EXPECT_EDITION" = "enterprise" ]; then
  for path in /api/v1/admin/backups/runs /api/v1/admin/audit /api/v1/egress/profiles; do
    code=$(status GET "$path")
    type=$(content_type "$path")
    case "$type" in
      text/html*) fail "$path answers HTML: the route is not registered" ;;
      *) if [ "$code" = "401" ] || [ "$code" = "403" ]; then
           pass "$path is registered"
         else
           fail "$path answered HTTP ${code}, expected 401"
         fi ;;
    esac
  done
fi

# 7. The frontend bundle and its declared extensions. An extension can be
#    declared, served, and never mounted - which is how the assistant vanished
#    while every artefact looked correct.
bundle=$(body / | sed -n 's/.*\(\/assets\/index-[A-Za-z0-9_-]*\.js\).*/\1/p' | head -n 1)
if [ -z "$bundle" ]; then
  fail "the application page references no bundle"
else
  if [ "$(status GET "$bundle")" = "200" ]; then
    pass "the application bundle is served"
  else
    fail "the application bundle ${bundle} is not served"
  fi
fi

config=$(body /config.js)
if [ -z "$config" ]; then
  fail "config.js is not served"
else
  pass "config.js is served"
  # Every declared extension must actually be fetchable. A 404 here is silent
  # in the browser: the console logs it and the feature simply is not there.
  # Collected before the loop rather than piped into it. A pipeline runs its
  # right-hand side in a subshell, so every failure counted here was counted in
  # a process that then exited: the line printed FAIL and the script still ended
  # with "Deployment looks healthy".
  declared_extensions=$(printf '%s' "$config" | grep -oE '"/extensions/[A-Za-z0-9_.-]+\.js"' | tr -d '"' | sort -u)
  for extension in $declared_extensions; do
    if [ "$(status GET "$extension")" = "200" ]; then
      pass "extension ${extension} is served"
    else
      fail "extension ${extension} is declared and not served"
    fi
  done
fi

# 7b. An extension that is served must have a backend able to answer it.
#
#     Serving the file is the easy half. A client sandbox served assistant.js
#     and llmaas.js perfectly while the edition declared neither feature and no
#     assistant was deployed: both sections appeared in the administration
#     screen and failed on the first click - one on a feature that is off, the
#     other on "no model gateway is configured". No artefact was wrong. The two
#     halves had simply never been compared, and only a person clicking found
#     out.
if [ "$SKIP_CLUSTER" != "1" ] && command -v kubectl >/dev/null 2>&1 && [ -n "$config" ]; then
  backend_env=$(kubectl -n "$NAMESPACE" get deployment noryx-backend \
    -o jsonpath='{range .spec.template.spec.containers[0].env[*]}{.name}={.value}{"\n"}{end}' 2>/dev/null)
  # A value taken from a secret reads as empty here, so presence is asked
  # separately from content: a credential this script cannot see is still
  # configured, and reporting it as missing would be a false alarm.
  env_value() { printf '%s\n' "$backend_env" | sed -n "s/^$1=//p" | head -n 1; }

  # Resolved, not merely declared.
  #
  # A credential comes from a secret, so the value above reads as empty and the
  # first version of this check asked only whether the variable was named in the
  # deployment. It is - with `optional: true` - on an installation whose secret
  # does not exist, where the variable is therefore unset at runtime and the
  # console answers "no model gateway is configured". The check reported a
  # gateway to show on an installation that had none, which is the same defect
  # this whole section exists to catch, one level down.
  env_resolves() {
    [ -n "$(env_value "$1")" ] && return 0
    local ref key
    ref=$(kubectl -n "$NAMESPACE" get deployment noryx-backend \
      -o jsonpath="{range .spec.template.spec.containers[0].env[?(@.name==\"$1\")]}{.valueFrom.secretKeyRef.name}{end}" 2>/dev/null)
    key=$(kubectl -n "$NAMESPACE" get deployment noryx-backend \
      -o jsonpath="{range .spec.template.spec.containers[0].env[?(@.name==\"$1\")]}{.valueFrom.secretKeyRef.key}{end}" 2>/dev/null)
    [ -n "$ref" ] || return 1
    kubectl -n "$NAMESPACE" get secret "$ref" -o jsonpath="{.data.$key}" 2>/dev/null | grep -q .
  }
  features=$(env_value NORYX_ENABLED_FEATURES | tr -d ' ')
  has_feature() { printf '%s' ",${features}," | grep -q ",$1,"; }

  for extension in $declared_extensions; do
    case "${extension##*/}" in
      assistant.js)
        if ! has_feature assistant; then
          fail "assistant.js is served and the assistant feature is not declared: the section appears and refuses"
        elif [ -z "$(env_value NORYX_ASSISTANT_URL)" ]; then
          fail "the assistant feature is declared with no NORYX_ASSISTANT_URL to reach"
        else
          pass "assistant.js has a backend that can answer"
        fi ;;
      llmaas.js)
        if [ -z "$(env_value NORYX_LLMAAS_BASE_URL)" ]; then
          fail "llmaas.js is served and no model gateway is configured: the console appears and refuses"
        elif ! env_resolves NORYX_LLMAAS_ADMIN_KEY; then
          fail "llmaas.js is served and no credential reaches the gateway: the console appears and refuses"
        else
          pass "llmaas.js has a gateway to show"
        fi ;;
    esac
  done

  # The other direction: a feature the installation declares with nothing
  # behind it. A rollout never reports this, because the component that is
  # missing is not the one being rolled out.
  if has_feature assistant; then
    assistant_service=$(env_value NORYX_ASSISTANT_URL | sed -e 's#^[a-z][a-z]*://##' -e 's#[:/].*##' -e 's#\..*##')
    case "$assistant_service" in
      ''|localhost|127*)
        fail "the assistant feature is declared and NORYX_ASSISTANT_URL still points at ${assistant_service:-nothing}" ;;
      *)
        if kubectl -n "$NAMESPACE" get "deployment/$assistant_service" >/dev/null 2>&1; then
          pass "the assistant the backend names is deployed"
        else
          fail "the assistant feature is declared and ${assistant_service} is not deployed in ${NAMESPACE}"
        fi ;;
    esac
  fi

  # Not a failure: an installation may sell the three built-in roles only. It
  # becomes one the day somebody adds a row to the matrix, because the role is
  # then accepted on write and neither listed nor assignable afterwards.
  if [ "$EXPECT_EDITION" = "enterprise" ] && ! has_feature custom_rbac_matrix; then
    printf '  note  custom_rbac_matrix is not declared: a role added to the matrix will not be assignable\n'
  fi
fi

# 8. Background workers. They are started at boot and never mentioned again, so
#    one silently not starting is invisible until the thing it watches fails -
#    which is how three nights passed with no backup.
if [ "$SKIP_CLUSTER" != "1" ] && command -v kubectl >/dev/null 2>&1; then
  # Read from the beginning, not the end. Workers announce themselves once, at
  # boot, so a tail of the last lines finds them on a pod started minutes ago
  # and never on one started last month: this reported all three workers dead
  # on an installation where all three were running, which is the kind of
  # false alarm that teaches an operator to stop reading the output.
  logs=$(kubectl -n "$NAMESPACE" logs deployment/noryx-backend --limit-bytes=20000 2>/dev/null)
  for worker in "workspace reaper started" "job watcher started" "health watcher started"; do
    if printf '%s' "$logs" | grep -q "$worker"; then
      pass "${worker%% started*} is running"
    else
      fail "${worker%% started*} did not start"
    fi
  done
  if printf '%s' "$logs" | grep -q "no alert webhook configured"; then
    printf '  note  no alert webhook is configured: conditions are recorded, nobody is told\n'
  fi

  # Whether this installation can judge a bearer token at all.
  #
  # The verifier is built once, at boot, from the identity provider's signing
  # keys. When that fetch failed the verifier was dropped and never rebuilt, so
  # every token was refused for the life of the process - and refused as "no
  # bearer token", naming the browser rather than the backend. One installation
  # ran twenty-five days that way: pods healthy, pages served, nobody able to
  # sign in. The fix retries, and this line is what would have found it on the
  # first morning.
  if printf '%s' "$logs" | grep -q "oidc verifier disabled"; then
    fail "the identity verifier is off: no bearer token can be accepted until this pod is restarted"
  elif printf '%s' "$logs" | grep -q "oidc verifier has no keys yet"; then
    printf '  note  the identity provider was not up at boot; keys are fetched on the first token\n'
  fi
fi

# 8b. The backend's own image, named twice.
#
#     `NORYX_PROJECT_FILES_IMAGE` runs the job that moves a project's files, and
#     it is the backend's own image. An upgrade performed with `kubectl set
#     image` changes the container and not the environment, so this value stays
#     on the version before - silently, because the old tag usually still exists.
#     It is only noticed on the day that tag has been pruned, and then as
#     ImagePullBackOff on somebody's file operation. One installation sat four
#     releases behind this way.
#
#     The Enterprise deploy script asserts the same equality before applying;
#     this brings the check to every installation, including the ones upgraded
#     by hand.
if [ "$SKIP_CLUSTER" != "1" ] && command -v kubectl >/dev/null 2>&1; then
  running_image=$(kubectl -n "$NAMESPACE" get deployment noryx-backend \
    -o jsonpath='{.spec.template.spec.containers[0].image}' 2>/dev/null)
  files_image=$(kubectl -n "$NAMESPACE" get deployment noryx-backend \
    -o jsonpath='{.spec.template.spec.containers[0].env[?(@.name=="NORYX_PROJECT_FILES_IMAGE")].value}' 2>/dev/null)
  if [ -z "$files_image" ]; then
    printf '  note  NORYX_PROJECT_FILES_IMAGE is not set; project file operations fall back to the default\n'
  elif [ "$files_image" = "$running_image" ]; then
    pass "the project-files image is the backend's own"
  else
    fail "the project-files image is ${files_image}, the backend runs ${running_image}: a file operation will pull the older one"
  fi
fi

# 9. The images the platform will ask Kubernetes to pull.
#
#    A workspace image named in the deployment and missing from the registry is
#    invisible until somebody launches a workspace: the platform is healthy,
#    the deployment is green, and the person waiting gets ImagePullBackOff. It
#    happened on the day of an upgrade - the backend asked for
#    noryx-vscode:0.1.2 and the registry only held 0.1.0.
#
#    Checked from a cluster node, because that is who has to pull it: a tag
#    that resolves from a laptop and not from the node is the same outage.
if [ "$SKIP_CLUSTER" != "1" ] && command -v kubectl >/dev/null 2>&1; then
  images=$(kubectl -n "$NAMESPACE" get deployment noryx-backend \
    -o jsonpath='{range .spec.template.spec.containers[0].env[*]}{.name}={.value}{"\n"}{end}' 2>/dev/null |
    grep -E '^NORYX_(WORKSPACE_[A-Z]+|PROJECT_FILES)_IMAGE=.+' | cut -d= -f2- | sort -u)
  for image in $images; do
    [ -z "$image" ] && continue
    probe="noryx-image-check-$(date +%s)-$$"
    kubectl -n "$NAMESPACE" run "$probe" --image="$image" --restart=Never --quiet \
      --overrides='{"spec":{"imagePullSecrets":[{"name":"harbor-regcred"}]}}' \
      --command -- /bin/true >/dev/null 2>&1 || true
    # Poll rather than wait on a condition: the probe exits immediately when
    # the pull works, so "not ready" is true both for a pod that pulled and
    # finished and for one that cannot pull at all.
    verdict="timeout"
    attempt=0
    while [ "$attempt" -lt 30 ]; do
      reason=$(kubectl -n "$NAMESPACE" get "pod/$probe" \
        -o jsonpath='{.status.containerStatuses[0].state.waiting.reason}' 2>/dev/null)
      phase=$(kubectl -n "$NAMESPACE" get "pod/$probe" -o jsonpath='{.status.phase}' 2>/dev/null)
      case "$reason" in
        ImagePullBackOff|ErrImagePull|InvalidImageName) verdict="unpullable"; break ;;
      esac
      case "$phase" in
        Running|Succeeded) verdict="pullable"; break ;;
      esac
      if kubectl -n "$NAMESPACE" get "pod/$probe" \
           -o jsonpath='{.status.containerStatuses[0].state.terminated.reason}' 2>/dev/null |
         grep -q .; then
        verdict="pullable"; break
      fi
      attempt=$((attempt + 1))
      sleep 2
    done
    kubectl -n "$NAMESPACE" delete "pod/$probe" --wait=false >/dev/null 2>&1 || true
    case "$verdict" in
      pullable)   pass "the cluster can pull ${image##*/}" ;;
      unpullable) fail "the cluster cannot pull ${image}: nothing that needs it will ever start" ;;
      *)          printf '  note  could not tell whether %s is pullable within a minute\n' "${image##*/}" ;;
    esac
  done

  # Pulling is the kubelet's job and resolving is the pod's, and they do not
  # use the same resolver. A registry named only in the nodes' /etc/hosts pulls
  # perfectly and cannot be reached from inside a pod, so every in-cluster
  # build fails at the push while everything else looks healthy.
  registry_host="$(printf '%s\n' $images | head -1 | cut -d/ -f1)"
  if [ -n "$registry_host" ] && printf '%s' "$registry_host" | grep -q '\.'; then
    probe="noryx-dns-check-$(date +%s)"
    resolved=""
    if kubectl -n "$NAMESPACE" run "$probe" --image=busybox:1.36 --restart=Never --quiet \
         --command -- nslookup "$registry_host" >/dev/null 2>&1; then
      for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
        phase=$(kubectl -n "$NAMESPACE" get "pod/$probe" -o jsonpath='{.status.phase}' 2>/dev/null)
        [ "$phase" = "Succeeded" ] && { resolved=yes; break; }
        [ "$phase" = "Failed" ] && break
        sleep 2
      done
    fi
    kubectl -n "$NAMESPACE" delete "pod/$probe" --wait=false >/dev/null 2>&1 || true
    if [ -n "$resolved" ]; then
      pass "a pod can resolve ${registry_host}"
    else
      fail "a pod cannot resolve ${registry_host}: images pull, and every in-cluster build will fail at the push"
    fi
  fi
fi

echo
if [ "$failures" -gt 0 ]; then
  echo "${failures} check(s) failed"
  exit 1
fi
echo "Deployment looks healthy"
