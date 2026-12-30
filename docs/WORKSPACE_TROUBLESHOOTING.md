# Workspace Troubleshooting (Blank Page / Open Flow)

This runbook targets `datalab.example.local` with path-based workspace routing:

- `/workspaces/<workspaceID>/...`
- no wildcard DNS required

## 1) Confirm deployed versions

```bash
curl -sk https://datalab.example.local/ | rg "FRONT_VERSION|ce-web"
curl -sk https://datalab.example.local/swagger/openapi.yaml | rg "^\\s*version:"
```

Expected for current fix line:

- front `ce-web-0.6.19+`
- back `0.5.21+`

## 2) Check workspace is running

```bash
ssh noryxlab-master 'KUBECONFIG=/home/stef/.kube/config kubectl -n noryx-loads get pods,svc -o wide'
ssh noryxlab-master 'KUBECONFIG=/home/stef/.kube/config kubectl -n noryx-loads get pvc -o wide'
```

If pod/service/PVC are missing, open will fail regardless of UI state.

Longhorn health check:

```bash
ssh noryxlab-master 'KUBECONFIG=/home/stef/.kube/config kubectl -n longhorn-system get pods'
```

## 3) Validate Jupyter HTML from workspace URL

Use the exact `accessUrl` returned by `GET /api/v1/workspaces`:

```bash
curl -sk "<BASE><accessUrl>" | head -n 5
```

Expected: HTML containing `JupyterLab` and `jupyter-config-data`.

## 4) Validate mandatory SSO protection

An anonymous request, including one with a legacy workspace token, must fail:

```bash
curl -sk "<BASE>/workspaces/<workspaceID>/lab?reset&token=<legacy-token>" \
  -o /tmp/anonymous-response.json -w "%{http_code}\n"
```

Expected: HTTP `401`. An authenticated project member with launch rights must
receive HTTP `200`.

## 5) Typical symptoms and causes

- Home page replaced by white page when clicking `Open`
  - front regression opening in same tab
  - fixed in `ce-web-0.6.17+`
- New tab opens but stays blank
  - session/cookie propagation issue in browser
  - validate the authenticated session and project RBAC (step 4)
- `workspace not found` on `/workspaces/<id>/...`
  - in-memory metadata reset after back restart
  - trigger `GET /api/v1/workspaces` authenticated to re-sync runtime records
- `403 insufficient role for workspace access/deletion`
  - caller is not `editor|admin` on workspace project
- an extension is absent from the activity bar
  - workspace trust / Restricted Mode: see section 8
- an extension's side panel stays blank, the editor itself works
  - module loading in WebKit: see section 9

## 6) Browser-side checks

- hard refresh (`Cmd+Shift+R`)
- allow popups for `datalab.example.local`
- check DevTools Network for first failing request under `/workspaces/<workspaceID>/...`
- if first failing response is JSON, read its `error` value and map with sections above
- the platform's checks all describe what the server **serves**; nothing
  describes what the browser **does** with it. A defect that lives entirely in
  the browser is invisible to every one of them - sections 8 and 9 are the method for
  that class.

## 7) The workspace reports "failed" seconds after launch

The pod is created, the container starts, and the workspace is `failed` within
a minute. Nothing in the backend log says why, because nothing went wrong on
the platform side: the bootstrap script exited non-zero and the pod, which has
`restartPolicy: Never`, went to phase `Failed`.

The bootstrap's own output is the answer, and it is only readable while the pod
exists - a validator run or a person clicking again will delete it:

```bash
ssh noryxlab-master 'sudo kubectl -n noryx-loads get pods | grep ^wks-'
ssh noryxlab-master 'sudo kubectl -n noryx-loads logs <pod> --all-containers --timestamps'
ssh noryxlab-master 'sudo kubectl -n noryx-loads get pod <pod> \
  -o jsonpath="{range .status.containerStatuses[*]}{.state}{end}"'
```

The container status carries the exit code, which narrows it immediately:

- **exit 2, "Permission denied" on a path under the profile mount.** Workspaces
  ran as root for a period, and what that root created inside the per-user
  profile volume stayed `root:root 0755`. The volume root is `0777`, so most of
  the tree is writable and only those directories are not. Three volumes on
  EMSE carried the residue on 2026-10-01, two belonging to people who could no
  longer start a workspace at all - their only symptom was the word "failed".

  The bootstrap now takes the tree back with `sudo chown` and tolerates the
  write when it cannot, so this should not recur. An older volume can be
  repaired directly by running a `busybox` pod that mounts the claim and
  `chown -R 1000:1000` it - 1000:1000 is the `noryx` user every shipped image
  runs as.

- **exit 127, "not found" naming a whole command line.** The launch command was
  passed as a single argv word, so the container looked for a program with that
  entire name. The platform now interposes a shell for a single word containing
  whitespace; an older caller sending `{"args":["python3 -m http.server 9000"]}`
  should send the words separately.

Checking ownership inside a profile volume, without touching it:

```bash
# A pod that mounts the claim read-only and prints what it finds.
sudo kubectl -n noryx-loads run profil-audit --rm -it --restart=Never \
  --image=busybox:1.36 \
  --overrides='{"spec":{"containers":[{"name":"main","image":"busybox:1.36",
    "command":["sh","-c","ls -ldn /p /p/jupyter/config"],
    "volumeMounts":[{"name":"p","mountPath":"/p","readOnly":true}]}],
    "volumes":[{"name":"p","persistentVolumeClaim":{"claimName":"profile-<user>","readOnly":true}}]}}'
```

Anything owned by `0 0` under the profile mount is the residue above.

**Workloads live in `noryx-loads`, not `noryx`.** The pod is named
`wks-<short id>` and carries neither the workspace's name nor the project's, so
grepping for either finds nothing. Three separate attempts to catch this
failure looked in the control-plane namespace and concluded, wrongly, that no
pod was ever created.

## 8) An extension is missing entirely from the activity bar

Before looking at anything else: VS Code opens the workspace as a multi-root
`.code-workspace`, and an **untrusted** workspace starts in Restricted Mode,
which disables every extension that does not declare support for it. Continue
declares none. The symptom is not an error - the icon is simply absent, or
present with an empty panel, and nothing appears in any log.

The platform launches the editor with `--disable-workspace-trust`, so this
should not happen. It is worth checking when it does, because the flag is
undocumented in `--help` and easy to lose in an edit:

```bash
kubectl -n noryx-loads exec <pod> -- sh -c \
  'tr "\0" " " < /proc/1/cmdline | grep -o "disable-workspace-trust"'
```

A person who hits this on an older build can get the extension back by
accepting the trust dialog - but note that decision is kept **in the browser**,
not in the profile volume, so it is lost on another browser, in a private
window, or when site data is cleared. An assistant that "worked last week" and
is now absent, with nothing changed on the platform, is usually this.

## 9) An extension's side panel is blank

The mechanism behind this section, in full, is `WEBVIEWS.md`.

The editor opens, files edit, the terminal works - and one extension's panel
stays empty. There is no error anywhere: not in the extension host log, not in
the backend, not in the access log, because **no request is made**.

An extension panel is a webview: a cross-origin iframe whose resources are
served by a service worker inside it. Three loads behave differently there,
and the difference is the whole diagnosis:

| how the panel loads its code | intercepted by the service worker |
| --- | --- |
| classic `<script src>`, stylesheets, `fetch()` | yes |
| `<script type="module">` and `import()`, in **WebKit** | **no** - they go to the network and fail TLS |

So in Safari, and in every browser on iOS and iPadOS, a panel built as an ES
module is blank while everything else in the editor is fine. Upstream:
[microsoft/vscode#355066](https://github.com/microsoft/vscode/issues/355066),
[coder/code-server#8227](https://github.com/coder/code-server/issues/8227).

### First: the platform's own frame headers

A page served `X-Frame-Options: DENY` cannot be framed **by anything,
including itself**, and the VS Code workbench frames its own origin for the
web worker extension host and for every webview. Until 0.80.3 the platform set
DENY on every route, the workspace proxy included, so no panel and no preview
could ever render through it - while the same editor reached directly worked.

```bash
curl -sD - -o /dev/null -H "Authorization: Bearer $TOKEN" \
  https://datalab.example.local/workspaces/<id>/ | grep -i x-frame-options
```

Expect `SAMEORIGIN` on `/workspaces/` and `/apps/`, `DENY` elsewhere. Anything
in front of the platform - an ingress, an ALB, a corporate proxy - can set this
header too, and a DENY added there has exactly the same effect.

### Next: not in a private window

Safari disables service workers in private browsing - they need to write to
disk (CacheStorage, IndexedDB) and private mode forbids it. A VS Code webview
serves all of its resources *through* its service worker, so **no extension
panel can ever render in a Safari private window**, however healthy the
platform is. Chrome's incognito keeps them, which is why the same test
disagrees between browsers.

A private window is the natural reflex for "let me try with a clean profile",
and it is the wrong instrument here: it removes the exact mechanism under test.
Diagnose in a normal window, and use a separate browser profile when a clean
state is really needed.

### Tell the two apart in ten seconds

Open a Markdown preview, or a notebook with saved outputs. Both are webviews
and both load classic scripts.

- preview renders, panel blank → module loading. The image's build-time fix
  did not run, or the extension changed how it loads its interface.
- preview blank too → the webview machinery itself. Check the service worker
  registered, and that the page is served over HTTPS on a real hostname.

### Measure it instead of guessing

```bash
python3 scripts/ops/webview_probe.py https://datalab.example.local/workspaces/<id>/ \
    --engine webkit --view Continue --expect "Select model"
```

It opens the editor in a real engine, **clicks the panel's activity-bar icon**,
reads the innermost webview frame, and exits non-zero when nothing rendered -
printing the console, page errors and failed requests of every frame, including
the webview's own, which the page's console does not show. Run it for both
`--engine webkit` and `--engine chrome` before publishing an environment image
tag: a panel that renders in one engine proves nothing about the other.

Two traps, both paid for:

- **Do not open the panel from the command palette.** Typing a view name there
  lands in VS Code's built-in Chat, which looks like an assistant panel,
  answers, and is not the extension under test. Click the icon.
- **Do not conclude from what the server serves.** The assets were served with
  a `200` throughout the incident of 2026-12-29; the defect was in what the
  browser did with them.

