# Verifying the images you are about to run

Every image the Noryx build pushes is signed. Verifying one takes a public key
and a single command, and it answers a question a registry cannot: **is this
the image its publisher built, or one somebody else pushed under the same
name?**

The public key is in this repository, `deploy/signing/noryx-images.pub`. It is
the only thing you need; the private key never leaves the build host.

```bash
cosign verify \
  --key deploy/signing/noryx-images.pub \
  --insecure-ignore-tlog \
  <registry>/noryx-ee/noryx-backend:<version>
```

A signed image prints the digest it covers and the checks that passed. An
unsigned one — or one signed by another key — exits non-zero and says so.

## Why `--insecure-ignore-tlog`, and why that name is misleading here

Cosign's default mode records every signature in a public transparency log and
checks it on verification. That is a good default for public images and the
wrong one for this product: it needs the internet to sign **and** to verify,
so an air-gapped installation could verify nothing at all — which is exactly
where a signature earns its keep.

So signatures are made with `--tlog-upload=false` and verified with
`--insecure-ignore-tlog`. The flag's name describes what is lost: there is no
public record that this signature was made at a given time, so a key that
leaks cannot be disowned retroactively through the log. What remains is the
guarantee that matters most here: the image was signed by the holder of this
key.

## What a signature does not tell you

It says who built the image, not that the image is free of vulnerabilities.
Those are different questions with different answers - see
`scripts/ops/scan-images.sh` for the second one, and
<https://www.noryxlab.ai/docs/security.html> for what is currently open.

It also does not check anything by itself. Until an installation enforces
verification at admission, a signature is something an operator can check, not
something the cluster refuses to run without. Enforcement is the next step and
is not built.

## Rotating the key

The private key lives in `~/.noryx-signing` on the build host, with its
passphrase beside it, readable by the build account alone. If either is
exposed, generate a new pair, replace the public key in this repository, and
re-sign the images still in use: old signatures made with the old key will
stop verifying, which is the point.
