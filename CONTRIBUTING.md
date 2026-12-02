# Contributing

Thank you for looking. Being honest about how this project is built will save
you time, so here it is before anything else.

## How this repository works

NoryxLab is an open-core product. The Community Edition is the whole core
workflow and it is genuinely open: MPL-2.0, no licence server, no capability
present-but-disabled. It is also developed by a company, against the needs of
installations in production, and most commits land directly on `main` rather
than through pull requests. That is a working method, not a closed door — but it
means the roadmap is ours and a large change you build alone may not fit it.

So: **talk to us before you build something big.** Open an issue describing
what you want to change and why. A paragraph is enough.

## What we are glad to receive

- **Bug reports.** The most useful thing anybody sends. What you ran, what the
  platform did, what you expected. A `kubectl` output beats a description.
- **Fixes.** A pull request that fixes a defect, with the test that fails
  without it, gets read quickly.
- **Documentation corrections.** If a document in `docs/` sent you down a wrong
  path, say so — that is a defect in the same sense as a crash.
- **Installation reports from unusual ground.** A distribution, a storage class,
  an OIDC provider or an S3 implementation we have not met. Whether it worked or
  not, both are worth knowing.

## What will not be merged here

- Enterprise capabilities. The Enterprise Edition is a separate binary and is
  not published in this repository. A patch that adds a feature gate to CE for
  something that belongs to EE is not a contribution we can take.
- Changes that make a capability *present but disabled*. The edition boundary
  exists so that absent means absent; see [`docs/EDITIONS.md`](docs/EDITIONS.md).
- Anything claiming a capability the platform cannot demonstrate on a running
  installation. That rule governs the documentation and the website too.

## Before you open a pull request

```bash
cd backend  && go build ./... && go test ./... && gofmt -l .
cd frontend && npm ci && npm run typecheck && npm run build
```

`gofmt -l .` must print nothing. The CI runs the same commands, so a run that
passes here passes there.

Keep a commit message factual: what changed, and why it had to. If a change
fixes something that was silently wrong, say what the wrong behaviour was —
that sentence is what somebody reads in a year.

## Licence

By contributing you agree that your contribution is licensed under the
[Mozilla Public License 2.0](LICENSE), the same licence as this repository.
There is no CLA to sign.

## Security

Do not open a public issue for a vulnerability. The reporting path, and what we
commit to in return, is [`SECURITY.md`](SECURITY.md).
