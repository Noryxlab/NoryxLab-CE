# Keycloak Setup (CE)

## Deployment

Keycloak is deployed in `noryx-ce` namespace and exposed under:

- `https://datalab.example.local/auth`

The deployment uses `--http-relative-path=/auth`.

## Bootstrap realm and first admin user

Run from a machine with cluster access:

```bash
NS=noryx-ce \
ADMIN_USER=admin \
ADMIN_PASS='<KEYCLOAK_ADMIN_PASSWORD>' \
BOOTSTRAP_USER=stef \
BOOTSTRAP_PASS='<SET_A_PASSWORD>' \
BOOTSTRAP_EMAIL='admin@example.org' \
scripts/keycloak/bootstrap-realm.sh
```

This script ensures:

- realm `noryx`
- realm role `noryx-admin`
- public client `noryx-api`
- user `stef` with role `noryx-admin`

## Version and organizations

The platform baseline uses Keycloak `26.7.5`.

`26.7.2` is the floor, not a preference: every earlier release carries
`CVE-2026-18963`, under which an unauthenticated attacker forces the password
reset of any user without the verification link and sets credentials of their
choosing. An installation that leaves the `reset-credentials` flow disabled is
not exploitable - that is how the three installations ran until 2026-12-30 -
but it is a realm setting, one click from being undone. **Do not enable
password reset on anything older than `26.7.2`.** The `organization` feature,
mandatory membership, and organization bootstrap are installed by the
Enterprise Edition overlay. Keycloak remains the source of truth for identities
when that extension is enabled.

The frontend image bundles `keycloak-js` because Keycloak 26 no longer serves
the legacy `/auth/js/keycloak.js` UMD adapter.

The common backend supports `NORYX_ORGANIZATION_REQUIRED=true`, but CE leaves it
disabled. The EE installation and recovery procedure is maintained in the EE
repository.

Operational details, API examples, guards, and troubleshooting are documented
in `docs/ORGANIZATIONS.md`.

Major Keycloak upgrades require a full database backup and all old Keycloak
nodes to be stopped before the new version migrates the schema. The schema is
not backward compatible after migration.

## Hardening the master realm, and keeping its console off the internet

Two things, and neither is optional on an installation reachable from outside.

**`scripts/keycloak/harden-realm.sh` now hardens `master` as well as the
platform realm.** It always logged in through `master` and walked straight
past it, which is why the users were protected and the administrators were
not. Re-run it on any installation created before `0.82.0`, and again after
restoring the identity database:

```bash
NS=noryx ./scripts/keycloak/harden-realm.sh
```

Temporary lockout only, on both realms: an installation often has a single
administrator, and a permanent lockout on that account shuts out the only
person who can lift it.

Measured on three installations on 2026-12-31: the `master` realm had
brute-force protection **disabled** while its console answered `200` from
anywhere, with no rate limiting in front. That is unlimited online password
guessing against the one account that owns every identity — therefore every
project, therefore the data. The `noryx` realm had been protected all along;
`master` was the one nobody looked at, because nobody signs into it daily.

**The console itself is blocked at the ingress**, by a route in
`deploy/k8s/base/noryx-api-ingressroute.yaml` that covers `/auth/admin` and
`/auth/realms/master`. Check it after any change to the ingress:

```bash
curl -s -o /dev/null -w '%{http_code}\n' https://<host>/auth/admin/master/console/
```

`403` or `404` is what you want. `200` means the rule is not in place.

Reaching the console when you need it, from a machine that can see the
cluster:

```bash
kubectl -n noryx port-forward deploy/keycloak 8080:8080
# then http://127.0.0.1:8080/auth/admin/
```

The platform is unaffected by the block: the backend talks to Keycloak over
the in-cluster service `http://keycloak:8080/auth`, never through the public
hostname. Confirm with `GET /api/v1/admin/organizations`, which goes through
Keycloak's admin API, after applying the rule.

## API auth config

`noryx-api` expects:

- issuer: `http://keycloak:8080/auth/realms/noryx`
- audience: `noryx-api`

## Getting a token quickly (password grant for tests)

```bash
curl -sk -X POST 'https://datalab.example.local/auth/realms/noryx/protocol/openid-connect/token' \
  -H 'Content-Type: application/x-www-form-urlencoded' \
  --data-urlencode 'grant_type=password' \
  --data-urlencode 'client_id=noryx-api' \
  --data-urlencode 'username=stef' \
  --data-urlencode 'password=<SET_A_PASSWORD>'
```

Use `access_token` as:

```bash
-H "Authorization: Bearer <access_token>"
```
