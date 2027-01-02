# Changelog

What each release of NoryxLab changed, in one sentence written for people who
do not run an installation. Operators of an installation get a longer entry -
what changed, what you have to do, what is still open - and so does anybody
evaluating the Enterprise edition; ask for it, or read the journal at
<https://www.noryxlab.ai/docs/releases.html>.

The Enterprise build number counts builds against a platform version:
`0.80.3-ee.1` is platform `0.80.3`, first Enterprise build. Community and
Enterprise share this history, because almost every change is a Community one.

Generated from the release journal when a release is cut - do not edit by
hand. The journal itself lives in the Enterprise repository, which is not
public; everything it is willing to say in public is here and on the site.

## 0.82.1-ee.1 — 2 January 2027

NoryxLab 0.82.1 fixes a defect the previous release exposed: the platform asked Keycloak for a new token before every administrative call, and Keycloak treated the burst as credential stuffing - disabling the account for a minute and leaving the nightly backup unable to confirm it was complete. The token is now kept for its lifetime.

## 0.82.0-ee.1 — 1 January 2027

NoryxLab 0.82.0 signs every image it publishes: one command and a public key tell you an image was built by its publisher and not pushed by somebody else under the same name - and it works on an air-gapped installation, which is where that question matters most. It also closes a hole found on our own installations: Keycloak's administration console was reachable from the internet with brute-force protection off on the administrators' realm.

## 0.81.2-ee.1 — 31 December 2026

NoryxLab 0.81.2 keeps a promise the previous release made: the workshop the AI assistant opens to read a project's code now always stops on its own, including when it cannot be asked how idle it is. Asking what runs in a project answers again. And the security scanning now runs on a clock and covers the images an installation actually serves, not only the ones the build just produced.

## 0.81.1-ee.1 — 30 December 2026

NoryxLab 0.81.1 names the project assistant what it is - the AI assistant - and ships the Keycloak and PostgreSQL versions that 0.81.0 fixed, so a fresh installation deploys them too.

## 0.81.0-ee.1 — 30 December 2026

NoryxLab 0.81.0 brings generative AI into a project. Ask a question about the project and the answer comes from its own code, data and workloads - nothing outside it. Describe an application, a job or an API and the assistant proposes the exact call the platform would make; you read it and apply it, and the audit trail records that you approved that call. It builds, starts and tests, and it never publishes: making something reachable from outside stays a human act on its own screen.

## 0.80.3-ee.1 — 30 December 2026

NoryxLab 0.80.3: extension panels work again in a workspace - the code assistant, Markdown previews, notebook renderers. A security header the platform set on every route forbade the editor from framing its own views; it now allows an application to frame itself, and nothing else.

## 0.80.2-ee.1 — 29 December 2026

NoryxLab 0.80.2: the code assistant is back in the editor. It came up blank in Safari and on iPad, and was missing from the side bar in every browser - two separate defects, one in how the extension loads its interface, one in the editor's Restricted Mode. Both are fixed, and a new check opens a real panel in two browser engines before an environment image can be published.

## 0.80.1-ee.1 — 29 December 2026

NoryxLab 0.80.1: an administrator keeps their rights when they arrive through a browser, and sharing an application now says exactly what it does - "any authenticated person" is a mode that requires signing in, and "anyone with the link" says so.

## 0.80.0-ee.1 — 29 December 2026

NoryxLab 0.80.0: opening a workspace takes seconds instead of a minute, the platform now watches its own image registry and says so when it stops answering, the console no longer shows features it cannot serve, and the installation procedure was replayed end to end on a clean machine before being corrected.

## 0.79.0-ee.1 — 30 November 2026

NoryxLab 0.79.0: data classification now carries your own installation's vocabulary - HDS, C4 - Secret, or the words of your own policy - and the rules that protected health data apply at every level you declare regulated.

## 0.78.0-ee.1 — 30 November 2026

NoryxLab 0.78.0: writing beside regulated data becomes a right that is named and watched, anyone can file the attestation of their training, a workload closed to the network installs its packages from the installation itself, and the platform no longer knows its object store or its registry by anything but their protocol.

## 0.77.0-ee.1 — 12 November 2026

NoryxLab 0.77.0: a matrix that says who may create what, dataset files that open in the browser instead of being downloaded, and every action traced to the account that performed it.

## 0.76.0-ee.144 — 12 November 2026

Every Go component is rebuilt with Go 1.26.11, which fixes an HTTP server crash (CVE-2026-97054). A project API token is deleted with its project.

## 0.76.0-ee.143 — 11 November 2026

When the directory rejects an account, the screen says which field and why, instead of failing without a reason.

## 0.76.0-ee.142 — 6 November 2026

You open a file in the explorer instead of downloading it to look at it: CSV and spreadsheets as tables, text, images, PDF, video, and a DICOM slice. On regulated data, reading follows the permission you hold, and bulk export stays refused.

## 0.76.0-ee.141 — 30 October 2026

A workspace on regulated data no longer reaches the internet, the clipboard of the 3D desktops no longer carries anything out, and a bucket whose tree is not recognised says where its read rule is declared.

## 0.76.0-ee.140 — 30 October 2026

The audit log names every act and says which credential acted: deleting a dataset is no longer a generic line signed with a name every component shares.

## 0.76.0-ee.139 — 30 October 2026

You read an object by its identifier, change a source, transfer an application, create a database from the screen — and deleting an API finally works.

## 0.76.0-ee.138 — 30 October 2026

A datasource can be lent for reading, and that is the only permission it has ever enforced.

## 0.76.0-ee.137 — 30 October 2026

/version.json reports the version actually being served.

## 0.76.0-ee.136 — 30 October 2026

The boxes on the supplied roles are yours: tick “Attach regulated data” on the user row if that is your rule.

## 0.76.0-ee.135 — 30 October 2026

Build and run logs read without terminal escape codes; the Go toolchain and the front-end image are up to date on their security fixes.

## 0.76.0-ee.134 — 30 October 2026

Building an environment revision can be found: in the row's menu, and the panel opens in front of you.

## 0.76.0-ee.133 — 27 October 2026

An administrator named in the directory is one on every project.

## 0.76.0-ee.132 — 27 October 2026

Adding someone to an organisation they already belong to is no longer an error.

## 0.76.0-ee.131 — 27 October 2026

Three words on data — Owner, Write, Read — the same on all four objects; a project role grants none of them.

## 0.76.0-ee.130 — 27 October 2026

An environment built from the blank template works; a failed build keeps its reason.

## 0.76.0-ee.129 — 27 October 2026

The permissions report says who can read, not who might reach; teams are named in it and reach their members.

## 0.76.0-ee.128 — 27 October 2026

Deactivating a service account works; the validator probes the creation matrix every night.

## 0.76.0-ee.127 — 27 October 2026

The role editor now speaks only of project roles; the creation matrix decides everywhere, administrators included.

## 0.76.0-ee.126 — 27 October 2026

An administrator appoints another from the person's record, or on joining; removing one meets three refusals.

## 0.76.0-ee.125 — 27 October 2026

A matrix says what each role may create — project, dataset, workspace, application — with three supplied roles and yours beside them, and the role is given on joining.

## 0.76.0-ee.124 — 27 October 2026

Fix: an RStudio session looped on its login page instead of opening.

## 0.76.0-ee.123 — 26 October 2026

Fix: viewing a job had been failing since the previous release.

## 0.76.0-ee.122 — 26 October 2026

Fix: launching a job had been failing since the previous release, and desktop sessions now name the data in the directory that opens.

## 0.76.0-ee.121 — 26 October 2026

An adversarial review of the access model: ten closures, among them a pod listing open without authentication and catalogue rows that carried patient identifiers.

## 0.76.0-ee.120 — 26 October 2026

The audit log now says what a session was allowed to mount, and no longer carries a session token.

## 0.76.0-ee.119 — 26 October 2026

A customer can now administer their own organisation — its teams, its members, what it owns — without being handed the keys to the whole platform.

## 0.76.0-ee.118 — 26 October 2026

An organisation appoints its administrators: belonging to one no longer grants any permission over what it owns, and reading health data now leaves a trace.

## 0.76.0-ee.117 — 23 October 2026

A workspace carries the permissions of the person who launched it: only they can open it, and the launch says what it did not mount for lack of permission on the data.

## 0.76.0-ee.116 — 23 October 2026

Owning data and being able to read it are two different things: an organisation administers what it owns, read or write is granted by name, and datasources can be lent like the rest of the catalogue.

## 0.76.0-ee.115 — 20 October 2026

An agent is drawn and edited on a canvas, files are filed by dragging them, and what you install in a workspace — a Python environment, a Slicer extension — now survives its shutdown.

## 0.76.0-ee.114 — 14 October 2026

Removing a dataset's registration never touches the contents of a regulated bucket, and every release runs the Enterprise test suite on the composed tree before building the image.

## 0.76.0-ee.113 — 12 October 2026

Jobs, scheduled jobs and restarted applications receive the project's extracts, repositories and dependencies, and the editor's code assistant runs on the installation's own GPU.

## 0.76.0-ee.112 — 12 October 2026

Two assistant tiers are offered in the editor, and the tier you pick is the one that answers.

## 0.76.0-ee.111 — 12 October 2026

Desktop sessions open again: the client resolved its address relative to its own page, and the path we forced on it sent it somewhere else.

## 0.76.0-ee.110 — 9 October 2026

A Git repository is checked by asking the server what git asks it, not a URL built alongside.

## 0.76.0-ee.109 — 9 October 2026

The same repository refusal is lifted where it had moved to: on attach.

## 0.76.0-ee.108 — 9 October 2026

A repository its owner can clone is no longer refused by the check that comes before it.

## 0.76.0-ee.107 — 9 October 2026

An installation can withdraw dataset downloads to a local machine; a workspace restarts, an Azure DevOps repository clones, and files drop into a dataset by dragging them.

## 0.76.0-ee.106 — 9 October 2026

A re-release of the previous build, with no announced change.

## 0.76.0-ee.105 — 9 October 2026

The platform validator deploys again: its rollout was failing and left the nightly check with nothing to run it.

## 0.76.0-ee.104 — 9 October 2026

The ParaView desktop is deployed on the test installation.

## 0.76.0-ee.103 — 9 October 2026

A re-release of the previous deployment.

## 0.76.0-ee.102 — 9 October 2026

First rollout of the ParaView desktop on the test installation.

## 0.76.0-ee.101 — 9 October 2026

The ParaView desktop ships as a working environment.

## 0.76.0-ee.100 — 9 October 2026

A ParaView desktop joins the environments: scientific visualisation happens inside the platform, without the data leaving it.

## 0.76.0-ee.99 — 8 October 2026

NoryxLab 0.76.0: the first version whose every later build carries a number readable from the platform itself.
