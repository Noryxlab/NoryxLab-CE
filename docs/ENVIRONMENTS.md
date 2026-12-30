# Environments Module (CE)

This document describes the current CE environment model and API.

## Model

Noryx CE treats an environment as:

- one target image (`destinationImage`)
- plus a list of build revisions (Kaniko jobs)

Each revision is linked to:

- `gitRepository`
- `gitRef`
- `dockerfilePath`
- optional `dockerfileContent` (inline edited content)
- `contextPath`
- `status`

The environments API aggregates build history by `(projectId, destinationImage)`.

## Current behavior

- project-scoped visibility: caller only sees environments for projects where caller has a role
- revisions are sorted by creation time (newest first)
- latest revision metadata is exposed directly on each environment item
- Dockerfile content can be fetched per revision (build ID)
- recommended registry namespace for environment images: `harbor.example.local/noryx-environments/...`

## Endpoints

- `GET /api/v1/environments`
- `GET /api/v1/builds`
- `POST /api/v1/builds`
- `GET /api/v1/builds/{buildID}/dockerfile`

Optional query filter:

- `projectId` on `GET /api/v1/environments` and `GET /api/v1/builds`

## UI (current CE)

In the `Environments` tab:

- submit a new build (repository/ref/dockerfile/context/destination)
- list environment entries (name, image, latest status, revision count)
- select an environment revision and load its Dockerfile
- edit Dockerfile inline
- submit a new build revision directly from edited Dockerfile content

## What an environment says it is

Each entry carries a `shape`, which is what the catalogue groups on: what
somebody gets when they launch it.

| `shape` | What opens |
| --- | --- |
| `notebook` | Jupyter — cells, with the result under the code |
| `editor` | VS Code — a project, a terminal, a debugger |
| `r` | RStudio — the R console, its plots and its packages |
| `desktop` | a desktop application in the browser (Slicer, ParaView, the mechanics bench) |
| `runtime` | nothing to open; a base for a job or an application |

It is **declared, not guessed**. The platform's own images declare theirs, and
so does each registered workspace kind through its catalogue entry; a project's
own build falls back on the IDEs it was found to offer, which keeps the
inference one level deep. Reading a shape off an image name in the interface
would have put that knowledge in a second place, wrong the first time somebody
renames an image.

`category` is a different question and stays what it was: `system` for an image
the platform publishes, `custom` for one a project builds. It says **who
published it**, not what it is — which is why it was a poor thing to group on.

`runtime` is the one worth saying out loud: a workspace launched on such an
image starts and has nothing to show. It is offered where an environment is
chosen and never where a workspace IDE is.

A shape this interface has never heard of — a newer backend against an older
console — is filed with the runtimes rather than filtered out. An environment
missing from the screen exists for nobody.

## The shipped images carry a patch

The VS Code base image withdraws the editor's Download and Upload entries at
build time, by a script in its own build context
(`environments/noryx-vscode/noryx-withdraw-file-transfer`). It asserts what it
matched and fails the build rather than producing an image that silently
offers them again, so a version bump of the editor is a red build and not a
quiet regression. See `HOW_DATA_LEAVES_A_WORKSPACE.md`.

The same image also rebundles the code assistant's panel
(`environments/noryx-vscode/noryx-continue-classic-gui`). Continue loads its
interface with `<script type="module">`, and WebKit does not route a webview's
module loads through the webview's service worker: they leave for the network,
towards a virtual host whose wildcard certificate does not cover a second
label, and die there. The panel is blank in Safari and in every browser on
iOS - with nothing in the extension host, nothing in the backend, and no
request reaching the server at all, because none is made. The script folds the
module graph into one classic script with esbuild (pinned by version and
sha256) and rewrites the extension's HTML template to load it. It asserts the
number of occurrences it rewrote, so a Continue release that changes that
template fails the build by name instead of shipping a panel that is blank in
every workspace at once. See `WORKSPACE_TROUBLESHOOTING.md`.

An environment built *from* that image inherits the patch, since it inherits
the filesystem. An environment that starts from an upstream image instead -
`FROM python:3.12-slim` and an editor installed by hand - does not, and the
platform does not patch what it did not build.

## The base image

A Dockerfile written in the environment screen may name a platform
environment without its registry — `FROM noryx-jupyter`, and `noryx-python`,
the name the Jupyter image used to carry. The platform rewrites those to the
image this installation is configured to run, keeping a tag chosen on purpose
and the `FROM`'s own options, and stores the resolved reference. A reference
that already names a registry, or an image the platform does not own such as
`python:3.12-slim`, is left exactly as written.

Without that, a bare name goes to Docker Hub: every environment started from
the blank template failed with "authentication required" against a registry
nobody had asked for.

## Building a revision

A revision is a record, not a state: an environment whose only revision
failed keeps showing that failure until a new revision is built. Nothing
replays a build.

From the environment list, the row menu offers *build a revision*, which opens
the panel on the environment's definition with its build project already
filled in — the project that built the previous revision. Creating an
environment still asks for the project explicitly and never defaults it,
because a build spends that project's quota and is attributed to it.

A failed revision keeps its reason. The build pod is deleted with its job
within the day, so the last error line is copied into the record when the
status is read, and shown beside the verdict in the revision list.

## Keeping the shipped images current

The in-cluster rebuild runs nightly and **rewrites the tag in place**. That is
what keeps a base-image security fix reaching people without anyone acting,
and it has a cost worth naming: the image behind `noryx-vscode:0.1.5` today is
not the one that tag named three weeks ago, so there is nothing to roll back
to when a rebuild changes behaviour. On 2026-12-29 the assistant panel went
blank in every workspace and no previous artifact existed to compare against.

Two rules follow, and the extension pins in the Dockerfile are the first:

- **the editor and its extensions move together, on purpose.** A frozen editor
  with extensions installed by name is not a pinned environment - the nightly
  rebuild takes whatever the registry serves that day, and Continue went from
  1.3 to 2.0 that way, between two nights, with nothing in the platform
  changed. Bump them as one set, monthly, with the image tag.
- **a tag is published only after a panel actually opened.** The platform's
  checks assert that extensions are installed, never that they render. See
  `WEBVIEWS.md` and `WORKSPACE_TROUBLESHOOTING.md` section 9 for `scripts/ops/webview_probe.py`,
  which must pass for both browser engines.

## Notes and limits

- Dockerfile fetch currently supports public repositories on:
  - `github.com`
  - `gitlab.com`
- if a revision was created with inline Dockerfile content, `GET /api/v1/builds/{buildID}/dockerfile` returns this stored inline content
- build list and status are synced from Kubernetes jobs (`app.kubernetes.io/name=noryx-build`)
- runtime namespace for jobs: `NORYX_WORKLOAD_NAMESPACE` (current deployment: `noryx-loads`)
