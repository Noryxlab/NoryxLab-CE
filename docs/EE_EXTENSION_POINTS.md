# CE Extension Points for EE

NoryxLab-CE keeps enterprise hooks explicit so NoryxLab-EE can extend behavior without forking CE handlers.

## Package

- `backend/internal/edition/hooks.go`

## Contracts

1. `RBACProvider`
- override global admin resolution
- override access to admin modules (`users`, `modules`, `workloads`)
- override project-action authorization with `CanAccessProjectAction(...)`
  - action IDs used by CE core:
    - `project.read`
    - `project.launch`
    - `project.build`
    - `project.manage_members`

2. `FeatureGate`
- central feature flags by name (default CE = disabled)

3. `AuditSink`
- structured event sink for sensitive actions (default CE = no-op)

## CE default behavior

- CE runs with `DefaultHooks()`.
- No enterprise feature is enabled by default.
- Existing CE behavior stays unchanged.

## EE integration strategy

- EE provides concrete implementations for RBAC/Feature/Audit.
- EE wiring is injected at handler initialization.
- Authorization decisions remain backend-side.

## Frontend mount points

The console loads Enterprise screens as ES modules at named points, rather than
by string-substituting into CE's source — which is what it used to do, against
exact markers like `'<article class="card span-12" data-admin-section="audit">'`,
so any refactor of CE silently broke EE. The contract lives in
`frontend/src/lib/extensions.ts` and is deliberately framework-agnostic: an
extension receives a bare DOM element and never has to match CE's React
version.

| Mount point | Where it renders |
| --- | --- |
| `admin.section` | a tab in the administration screen |
| `project.section` | a section inside one project, reached at `m/:extensionId` |
| `catalog.section` | a tab in the catalogue |
| `shell.overlay` | floats above the shell on every screen |

`project.section` is scoped: the host passes `context.projectId`, because a
module rendered inside a project has no other way to learn which one, and
reading the URL would couple it to this application's routing. The host
remounts it when that identifier changes.

**An extension must carry its own styles.** Tailwind emits only the utilities it
finds while scanning *this* repository, so a class an extension uses and
Community happens not to use does not exist in the stylesheet. Extensions inject
their own stylesheet and take colour, spacing and shadow from the `--noryx-*`
custom properties, which are the same ones brand overrides go through.

### Shipping one is three things, not one

A file in the image serves nothing on its own. All three are required, and
missing any of them fails silently:

1. **A key in the `noryx-frontend-config` ConfigMap**, holding the module.
2. **A `subPath` volumeMount** at
   `/usr/share/nginx/html/extensions/<name>.js`. Each extension is mounted file
   by file, so a new one needs its own mount — a key with no mount is served as
   `404` with no error anywhere. `subPath` also freezes the file at pod
   creation, so the frontend must be restarted after the ConfigMap changes; a
   mounted ConfigMap updating on its own does not apply here.
3. **A declaration in the runtime configuration** the console reads at boot. A
   file shipped and never declared is served, costs nothing, and never appears.

`scripts/provision-frontend-extensions.sh` in NoryxLab-EE does the first two and
refuses the third if it is missing.
