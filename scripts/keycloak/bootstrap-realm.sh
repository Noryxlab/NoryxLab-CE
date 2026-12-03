#!/usr/bin/env bash
# Creates the realm a Noryx installation needs: the roles, the two clients, and
# a first administrator.
#
# Two clients, not one, and the distinction matters because getting it wrong
# produces two different failures that look nothing alike:
#
#   - `noryx-frontend` is what a person logs in through. Public client,
#     standard flow, redirect URIs on the platform domain.
#   - `noryx-api` exists only to be an *audience*. The backend checks that the
#     token it receives was issued for `noryx-api`; the client itself has no
#     flow of its own once `harden-realm.sh` has run.
#
# Until 2026-12-03 this script created only `noryx-api`, so an installation
# built by following the documentation to the letter ended at a Keycloak page
# reading "We are sorry... Client not found." Nobody could open a session, and
# it was only visible at the last step, after building images and standing up
# the cluster, storage, registry and certificate.
#
# The audience mapper below is the other half of the same fix. Without it the
# login succeeds and the API rejects the token a second later, which is a far
# harder failure to read than a missing client: the browser shows a signed-in
# user and every call returns 401.
set -euo pipefail

NS="${NS:-noryx}"
REALM="${REALM:-noryx}"
ADMIN_USER="${ADMIN_USER:-admin}"
ADMIN_PASS="${ADMIN_PASS:-change-me}"
BOOTSTRAP_USER="${BOOTSTRAP_USER:-stef}"
BOOTSTRAP_PASS="${BOOTSTRAP_PASS:-change-me-stef}"
BOOTSTRAP_EMAIL="${BOOTSTRAP_EMAIL:-admin@example.org}"
# Keycloak's declarative user profile marks firstName and lastName required,
# so an account created without them is "not fully set up" - and that is not a
# cosmetic gap:
#
#   - the direct access grant refuses it outright, with
#     error="resolve_required_actions". That breaks this repository's own
#     scripts/verify-api-contracts.sh and scripts/seed-test-data.sh, which
#     obtain their tokens that way.
#   - at the first browser sign-in the person is shown a profile form they
#     were not told to expect.
#
# Found on 2026-12-03, on an installation where everything else was green.
# They default to the username because inventing a name for somebody is worse
# than an obvious placeholder they correct on their own profile page.
BOOTSTRAP_FIRST_NAME="${BOOTSTRAP_FIRST_NAME:-${BOOTSTRAP_USER}}"
BOOTSTRAP_LAST_NAME="${BOOTSTRAP_LAST_NAME:-${BOOTSTRAP_USER}}"
API_CLIENT_ID="${API_CLIENT_ID:-noryx-api}"
FRONTEND_CLIENT_ID="${FRONTEND_CLIENT_ID:-noryx-frontend}"
# The platform's public name, which is what the redirect URIs are built from.
# Required: a wildcard redirect on a public client hands an authorization code
# to any address an attacker names, so there is no safe default to fall back on.
PUBLIC_DOMAIN="${PUBLIC_DOMAIN:-}"
KUBECTL="${KUBECTL:-kubectl}"

if [[ -z "${PUBLIC_DOMAIN}" ]]; then
  cat >&2 <<'USAGE'
PUBLIC_DOMAIN is not set, and it has no default on purpose.

The frontend client needs the exact addresses Keycloak is allowed to send a
user back to. A wildcard would accept any of them, which on a public client is
enough to steal a session.

  PUBLIC_DOMAIN=datalab.example.org scripts/keycloak/bootstrap-realm.sh
USAGE
  exit 2
fi

pod="$(${KUBECTL} -n "$NS" get pod -l app=keycloak -o jsonpath='{.items[0].metadata.name}')"

exec_kc() {
  ${KUBECTL} -n "$NS" exec "$pod" -- /opt/keycloak/bin/kcadm.sh "$@"
}

# Why this is not `exec_kc get ... | grep -q`.
#
# `grep -q` exits as soon as it matches, which closes the pipe while kubectl is
# still writing. kubectl dies of SIGPIPE and returns 141, and under
# `set -o pipefail` that becomes the status of the whole pipeline - so a
# successful search reports failure. The condition then reads "this object does
# not exist" for an object that plainly does, and the script tries to create it
# again.
#
# It is worse than a plain bug because it depends on timing: the first run, on
# an empty realm, matches nothing, so grep reads to the end and exits 1
# honestly. Only the second run breaks, with "Client noryx-api already exists".
# Found on 2026-12-03 re-running the installer on a realm it had just built.
exists() {
  local output
  output="$(exec_kc get "$1" 2>/dev/null || true)"
  case "$output" in
    *'"'"$2"'"'*) return 0 ;;
    *) return 1 ;;
  esac
}

exec_kc config credentials --server http://127.0.0.1:8080/auth --realm master --user "$ADMIN_USER" --password "$ADMIN_PASS" >/dev/null

if ! exec_kc get "realms/$REALM" >/dev/null 2>&1; then
  exec_kc create realms -s realm="$REALM" -s enabled=true >/dev/null
fi

if ! exec_kc get "realms/$REALM/roles/noryx-admin" >/dev/null 2>&1; then
  exec_kc create "realms/$REALM/roles" -s name=noryx-admin >/dev/null
fi

# The audience client. `harden-realm.sh` closes its flows afterwards; it is
# created with them open so the contract and seed scripts, which use the direct
# access grant, can run against a realm that has not been hardened yet.
if ! exists "realms/$REALM/clients?clientId=$API_CLIENT_ID" clientId; then
  exec_kc create "realms/$REALM/clients" \
    -s clientId="$API_CLIENT_ID" \
    -s publicClient=true \
    -s standardFlowEnabled=true \
    -s directAccessGrantsEnabled=true \
    -s 'redirectUris=["*"]' \
    -s 'webOrigins=["*"]' >/dev/null
fi

# The client people log in through. Both schemes are listed because an
# installation reached over plain HTTP before its certificate is issued still
# has to be able to log in - which is the state every new installation is in
# for its first few minutes.
if ! exists "realms/$REALM/clients?clientId=$FRONTEND_CLIENT_ID" clientId; then
  exec_kc create "realms/$REALM/clients" \
    -s clientId="$FRONTEND_CLIENT_ID" \
    -s publicClient=true \
    -s standardFlowEnabled=true \
    -s directAccessGrantsEnabled=false \
    -s implicitFlowEnabled=false \
    -s 'attributes={"pkce.code.challenge.method":"S256","post.logout.redirect.uris":"+"}' \
    -s "redirectUris=[\"https://${PUBLIC_DOMAIN}/*\",\"http://${PUBLIC_DOMAIN}/*\"]" \
    -s "webOrigins=[\"https://${PUBLIC_DOMAIN}\",\"http://${PUBLIC_DOMAIN}\"]" \
    -s "baseUrl=https://${PUBLIC_DOMAIN}/" >/dev/null
  printf 'Client %s created for https://%s\n' "$FRONTEND_CLIENT_ID" "$PUBLIC_DOMAIN"
fi

# Put `noryx-api` in the audience of the tokens the frontend obtains. Keycloak
# does not do this on its own: without the mapper, `aud` carries only `account`
# and the backend rejects every call from a user who has just logged in
# successfully.
frontend_uuid="$(
  exec_kc get "realms/$REALM/clients?clientId=$FRONTEND_CLIENT_ID" --fields id |
    sed -n 's/.*"id" *: *"\([^"]*\)".*/\1/p' | head -n 1
)"
if [[ -z "$frontend_uuid" ]]; then
  printf 'Client %s was not created; cannot add the audience mapper.\n' "$FRONTEND_CLIENT_ID" >&2
  exit 1
fi

if ! exists "realms/$REALM/clients/$frontend_uuid/protocol-mappers/models" "${API_CLIENT_ID}-audience"; then
  exec_kc create "realms/$REALM/clients/$frontend_uuid/protocol-mappers/models" \
    -s "name=${API_CLIENT_ID}-audience" \
    -s protocol=openid-connect \
    -s protocolMapper=oidc-audience-mapper \
    -s "config={\"included.client.audience\":\"${API_CLIENT_ID}\",\"access.token.claim\":\"true\",\"id.token.claim\":\"false\"}" >/dev/null
  printf 'Token audience %s added to client %s.\n' "$API_CLIENT_ID" "$FRONTEND_CLIENT_ID"
fi

if exists "realms/$REALM/users?username=$BOOTSTRAP_USER" username; then
  printf 'User %s already exists; its password is left as it is.\n' "$BOOTSTRAP_USER"
else
  exec_kc create "realms/$REALM/users" \
    -s username="$BOOTSTRAP_USER" \
    -s enabled=true \
    -s email="$BOOTSTRAP_EMAIL" \
    -s emailVerified=true \
    -s firstName="$BOOTSTRAP_FIRST_NAME" \
    -s lastName="$BOOTSTRAP_LAST_NAME" >/dev/null
  # Set only on creation. Re-running the installer must not reset a password an
  # administrator has since changed - and once `harden-realm.sh` has applied
  # `passwordHistory(3)`, setting the same one again is refused outright.
  exec_kc set-password -r "$REALM" --username "$BOOTSTRAP_USER" \
    --new-password "$BOOTSTRAP_PASS" --temporary=false >/dev/null
fi

exec_kc add-roles -r "$REALM" --uusername "$BOOTSTRAP_USER" --rolename noryx-admin >/dev/null

echo "Realm $REALM ready: clients $FRONTEND_CLIENT_ID (login) and $API_CLIENT_ID (audience)."
echo "User $BOOTSTRAP_USER is noryx-admin."
