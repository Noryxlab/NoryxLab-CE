# Webviews: how an extension panel actually reaches a person

Every panel an editor extension draws - the code assistant, a Markdown
preview, a notebook renderer, a diagram - is a **webview**: an iframe the
workbench creates, on an origin of its own, whose resources are served by a
service worker running inside it. That machinery has four separate
preconditions, and when any one of them fails the result is identical and
mute: the panel is empty, the extension host reports nothing, the backend logs
nothing, and no request reaches the server, because none is made.

This file exists because that symptom cost a full day on 2026-12-29/30, and
because every control the platform had answered "fine" throughout: the
extension was installed, it was activated, its interface was served with a
200. None of them described what the browser did next. **That is the gap to
keep in mind: our checks watch what we serve, not what the browser does with
it.**

## The four preconditions

**1. The page may be framed by itself.** The workbench builds iframes of its
own origin - the web worker extension host, and every webview. A response
carrying `X-Frame-Options: DENY` forbids framing *at all*, itself included, so
every panel dies while files, editing and the terminal keep working. The
platform sets `SAMEORIGIN` on `/workspaces/` and `/apps/` since 0.80.3; it set
`DENY` everywhere before. Anything in front of the platform can set this
header too, and a DENY added at an ingress has exactly the same effect.

**2. The browser allows service workers.** All webview content is served
through one. Safari disables service workers in **private browsing** - they
need to write to disk - so no panel can ever render in a Safari private
window, however healthy the platform is. Chrome's incognito keeps them, which
is why the same test disagrees between browsers. Use a separate browser
profile when a clean state is needed; a private window removes the mechanism
under test.

**3. The webview's own hostname satisfies its check.** The host page computes
`sha-256(parentOrigin + a per-session salt)` in base 32 and refuses to signal
readiness unless its own `location.hostname` is that hash, or starts with it:

    throw new Error(`Expected '${parentOriginHash}' as hostname or subdomain!`)

The salt changes per panel, so only a **wildcard** domain can serve it.
Microsoft's `vscode-cdn.net` is that wildcard and the editor points at it by
default. Serving webviews from our own host without a wildcard is not degraded
but refused. Two traps follow: removing
`webviewContentExternalBaseUrlTemplate` from `product.json` changes nothing -
the web client does not read `product.json`, and the bundle falls back to the
same hardcoded CDN; and an air-gapped installation cannot reach that CDN at
all, which is an open product question, not a solved one.

**4. The extension is allowed to run.** A multi-root `.code-workspace` is
untrusted by default, and Restricted Mode disables every extension that does
not declare support for it - Continue declares none, so it is absent
entirely rather than blank. The platform launches the editor with
`--disable-workspace-trust` since 0.80.2. That flag is undocumented in
`--help` and real: the server builds the page with
`enableWorkspaceTrust: !args["disable-workspace-trust"]`. Settings do not
substitute for it - `security.workspace.trust.enabled` is application-scoped,
so it is ignored in both the Machine settings the image ships and the User
settings of `--user-data-dir`. And the trust decision, when it is granted by
hand, is kept **by the browser**, not in the profile volume: it is lost on
another browser or when site data is cleared, which is how an assistant
"stops working" with nothing changed on the platform.

## How an extension loads its interface matters

Resources inside a webview are fetched through its service worker. **WebKit
does not route module loads that way** - neither `<script type="module">` nor
a dynamic `import()`. They go to the network instead, against a virtual
resource host whose certificate cannot match, and fail with "The certificate
for this server is invalid" / "TypeError: Importing a module script failed".
Classic scripts, stylesheets and `fetch()` are intercepted and work.

So a panel built as an ES module is blank in Safari and on every browser on
iOS, while the Markdown preview beside it renders. The editor image folds
Continue's interface into a single classic script at build time for exactly
this reason - see `environments/noryx-vscode/noryx-continue-classic-gui` and
`ENVIRONMENTS.md`.

## Measuring instead of guessing

```bash
python3 scripts/ops/webview_probe.py <editor url> \
    --engine webkit --view Continue --expect "Select model"
```

It opens the editor in a real engine, **clicks the panel's activity-bar
icon**, reads the innermost webview frame and exits non-zero when nothing
rendered, printing the console, page errors and failed requests of every
frame - including the webview's own, which the page's console does not show.
Run it for `--engine webkit` and `--engine chrome` before publishing an
environment image tag.

Four rules, each bought with hours:

- **Click the icon, never the command palette.** Typing a view name there
  lands in VS Code's built-in Chat, which looks like an assistant panel,
  answers, and is not the extension under test.
- **Probe the path people use.** A bare editor route, or a `kubectl
  port-forward`, bypasses the proxy and its headers - which is precisely where
  the 0.80.3 defect lived. Authenticate with an API token
  (`Authorization: Bearer`) and probe the real public URL.
- **Separate the layers with a built-in webview.** A Markdown preview and a
  notebook with saved outputs need no extension. Preview renders and the panel
  does not → the extension or how it loads its interface. Neither renders →
  the machinery itself, so start at precondition 1.
- **A 200 proves nothing.** Every asset was served correctly throughout the
  incident. The defect was in a response header and in the browser's reaction
  to it.
