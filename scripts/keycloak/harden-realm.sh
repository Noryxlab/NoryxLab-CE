#!/usr/bin/env bash
# Applies the realm settings a production installation needs and that a realm
# created by `bootstrap-realm.sh` does not have.
#
# Three things were open on both production platforms until 2026-09-04:
#
#   - `noryx-api` is a *public* client that had the direct access grant
#     (username + password straight to the token endpoint) enabled, with
#     `redirectUris: ["*"]` and `webOrigins: ["*"]`. A public client with a
#     wildcard redirect hands an authorization code to any address an attacker
#     names, and needs no secret to exchange it.
#   - brute force detection was off, so that endpoint could be tried without
#     limit.
#   - no password policy at all: a one-character password was accepted.
#
# `noryx-api` exists only to be an audience: the interface logs in through
# `noryx-frontend`, and the backend checks the `noryx-api` audience on the
# resulting token. So it needs no flow of its own.
#
# The password policy applies to passwords set from now on. Existing users are
# not locked out and are not forced to change anything.
#
# Note for development: `scripts/verify-api-contracts.sh` and
# `scripts/seed-test-data.sh` obtain tokens through the direct access grant.
# They work against a realm from `bootstrap-realm.sh`; they do not work against
# a realm this script has hardened, which is the point.
set -euo pipefail

NS="${NS:-noryx}"
REALM="${REALM:-noryx}"
API_CLIENT_ID="${API_CLIENT_ID:-noryx-api}"
FRONTEND_CLIENT_ID="${FRONTEND_CLIENT_ID:-noryx-frontend}"
KUBECTL="${KUBECTL:-kubectl}"
# Passwords already in use are not affected; this is what new ones must meet.
PASSWORD_POLICY="${PASSWORD_POLICY:-length(12) and notUsername and notEmail and passwordHistory(3)}"
FAILURE_FACTOR="${FAILURE_FACTOR:-10}"
# How long a session survives with nothing happening, and how long it may last
# at all. Keycloak's default idle timeout is 30 minutes, which is a reasonable
# posture for a bank and a poor one here: "nothing happening" means no request,
# not no human, so reading one screen for half an hour ended the session and
# the next click landed on a sign-in page. Four hours covers a working session;
# the ten-hour ceiling still forces a fresh sign-in every day.
SESSION_IDLE_SECONDS="${SESSION_IDLE_SECONDS:-14400}"
SESSION_MAX_SECONDS="${SESSION_MAX_SECONDS:-36000}"
# How long an access token lives, which is not how long a session lasts.
#
# Keycloak's default is five minutes and we had never set it, so both
# installations ran on it. The interface refreshes the token on the next
# request, so five minutes is invisible on a good link - and on a bad one every
# brief interruption fell inside a refresh window and ended the session. A user
# on a corporate network that drops now and then reported losing the platform
# periodically, which is what it looks like from their side.
#
# Thirty minutes makes an unstable link survivable without changing how long a
# session lasts: the idle timeout and the ceiling above are untouched. The cost
# is that a stolen access token stays usable for that long, which is the trade
# this number is.
ACCESS_TOKEN_SECONDS="${ACCESS_TOKEN_SECONDS:-1800}"

pod="$(${KUBECTL} -n "${NS}" get pod -l app=keycloak -o jsonpath='{.items[0].metadata.name}')"

${KUBECTL} -n "${NS}" exec -i "${pod}" -- bash -s -- \
  "${REALM}" "${API_CLIENT_ID}" "${PASSWORD_POLICY}" "${FAILURE_FACTOR}" "${FRONTEND_CLIENT_ID}" \
  "${SESSION_IDLE_SECONDS}" "${SESSION_MAX_SECONDS}" "${ACCESS_TOKEN_SECONDS}" <<'INNER'
set -euo pipefail
REALM="$1"
API_CLIENT_ID="$2"
PASSWORD_POLICY="$3"
FAILURE_FACTOR="$4"
FRONTEND_CLIENT_ID="$5"
SESSION_IDLE_SECONDS="$6"
SESSION_MAX_SECONDS="$7"
ACCESS_TOKEN_SECONDS="$8"

KC=/opt/keycloak/bin/kcadm.sh
CFG=/tmp/kcadm-harden.config

"$KC" config credentials --config "$CFG" \
  --server http://127.0.0.1:8080/auth \
  --realm master \
  --user "$KC_BOOTSTRAP_ADMIN_USERNAME" \
  --password "$KC_BOOTSTRAP_ADMIN_PASSWORD" >/dev/null

# Lock an account out temporarily rather than permanently: a permanent lockout
# turns a password-guessing attempt against a colleague into a way to remove
# them from the platform until an administrator intervenes.
"$KC" update "realms/$REALM" --config "$CFG" \
  -s bruteForceProtected=true \
  -s permanentLockout=false \
  -s failureFactor="$FAILURE_FACTOR" \
  -s waitIncrementSeconds=60 \
  -s maxFailureWaitSeconds=900 \
  -s quickLoginCheckMilliSeconds=1000 \
  -s minimumQuickLoginWaitSeconds=60 \
  -s "passwordPolicy=$PASSWORD_POLICY" \
  -s ssoSessionIdleTimeout="$SESSION_IDLE_SECONDS" \
  -s ssoSessionMaxLifespan="$SESSION_MAX_SECONDS" \
  -s accessTokenLifespan="$ACCESS_TOKEN_SECONDS" >/dev/null
printf 'Realm %s: brute force detection on (%s attempts), password policy set.\n' "$REALM" "$FAILURE_FACTOR"
printf 'Sessions: %sh idle, %sh maximum, access token %s min.\n' \
  "$((SESSION_IDLE_SECONDS / 3600))" "$((SESSION_MAX_SECONDS / 3600))" "$((ACCESS_TOKEN_SECONDS / 60))"

# And the master realm, which this script used to walk straight past.
#
# It logs in through `master` on every run and hardened only the platform
# realm, so on three installations measured on 2026-12-31 the users were
# protected and the administrators were not: `bruteForceProtected` was false
# on `master` while its console answered 200 from the internet, with no rate
# limiting in front. Unlimited online password guessing against the one
# account that owns every identity - therefore every project, therefore the
# data.
#
# Temporary lockout here too, and for a sharper reason than above: an
# installation often has a single administrator, so a permanent lockout on
# that account shuts out the only person who could lift it.
#
# The other half of this is an ingress rule that keeps `/auth/admin` and
# `/auth/realms/master` off the internet - see deploy/k8s/base/noryx-api-ingressroute.yaml
# and docs/KEYCLOAK_SETUP.md. A realm hardened behind an exposed console is
# better than nothing and is not the posture to ship.
# Sans le controle des « connexions trop rapprochees », contrairement au
# royaume des utilisateurs.
#
# Ce controle desactive un compte une minute quand deux connexions REUSSIES
# du meme utilisateur se suivent a moins d'une seconde. Sur un royaume
# d'humains c'est un signal de bourrinage ; sur `master`, le seul utilisateur
# est le compte de service de la plateforme, qui enchaine legitimement
# plusieurs appels d'administration dans la meme milliseconde.
#
# Pose le 31/12/2026, il a desactive ce compte soixante secondes trois nuits
# de suite : le controle de sauvegarde ne pouvait plus compter les
# utilisateurs et se declarait incomplet, par courriel, a 2 h du matin. La
# cause de fond - un jeton redemande a chaque appel - est corrigee dans
# `internal/iam/keycloak`, et ce reglage reste neutralise parce qu'il protege
# des humains d'une attaque qu'un compte de service ne subit pas.
#
# Le comptage des echecs, lui, reste actif : c'est la protection qui compte.
"$KC" update realms/master --config "$CFG" \
  -s bruteForceProtected=true \
  -s permanentLockout=false \
  -s failureFactor="$FAILURE_FACTOR" \
  -s waitIncrementSeconds=60 \
  -s maxFailureWaitSeconds=900 \
  -s maxDeltaTimeSeconds=43200 \
  -s quickLoginCheckMilliSeconds=0 >/dev/null
printf 'Realm master: brute force detection on (%s attempts), temporary lockout.\n' "$FAILURE_FACTOR"


# Keycloak binds its `organization` client scope as *optional*, so the claim
# only appears when a client asks for it by name. The interface asks for
# `openid profile email`, so it never arrived: every user saw a platform where
# they belonged to no organization, while Keycloak held the memberships all
# along. Making it a default scope puts the claim in the token every time.
frontend_client_id="$(
  {
    "$KC" get "clients?clientId=$FRONTEND_CLIENT_ID" -r "$REALM" --config "$CFG" --fields id |
      sed -n 's/.*"id" : "\([^"]*\)".*/\1/p' |
      head -n 1
  } || true
)"
organization_scope_id="$(
  {
    "$KC" get client-scopes -r "$REALM" --config "$CFG" --fields id,name |
      tr -d ' \n' |
      sed -n 's/.*{"id":"\([^"]*\)","name":"organization"}.*/\1/p' |
      head -n 1
  } || true
)"
if [[ -n "$frontend_client_id" && -n "$organization_scope_id" ]]; then
  # A scope cannot be in both lists: Keycloak accepts the second call and
  # silently keeps the first binding, which is how this looked applied while
  # the token still carried nothing. Remove it from the optional list first.
  "$KC" delete "clients/$frontend_client_id/optional-client-scopes/$organization_scope_id" \
    -r "$REALM" --config "$CFG" >/dev/null 2>&1 || true
  "$KC" update "clients/$frontend_client_id/default-client-scopes/$organization_scope_id" \
    -r "$REALM" --config "$CFG" >/dev/null 2>&1 || true
  printf 'Client %s now carries the organization claim by default.\n' "$FRONTEND_CLIENT_ID"
else
  printf 'No organization client scope in realm %s; the interface will show no organizations.\n' "$REALM" >&2
fi

# `|| true`: the lookup ends in a grep, which exits 1 when the client is
# absent. Under `set -euo pipefail` that would abort here instead of reporting
# the absence.
api_client_id="$(
  {
    "$KC" get "clients?clientId=$API_CLIENT_ID" -r "$REALM" --config "$CFG" --fields id |
      sed -n 's/.*"id" : "\([^"]*\)".*/\1/p' |
      head -n 1
  } || true
)"

if [[ -z "$api_client_id" ]]; then
  printf 'Client %s does not exist in realm %s; nothing to close.\n' "$API_CLIENT_ID" "$REALM" >&2
  exit 0
fi

"$KC" update "clients/$api_client_id" -r "$REALM" --config "$CFG" \
  -s directAccessGrantsEnabled=false \
  -s standardFlowEnabled=false \
  -s implicitFlowEnabled=false \
  -s 'redirectUris=[]' \
  -s 'webOrigins=[]' >/dev/null
printf 'Client %s is now an audience only: no login flow, no redirect URIs.\n' "$API_CLIENT_ID"
INNER
