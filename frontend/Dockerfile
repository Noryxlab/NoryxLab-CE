# Build stage: compiles the application into hashed, minified assets.
#
# This replaces the previous model, where the whole UI was a single 504 KB
# index.html embedded verbatim in a Kubernetes ConfigMap. That shipped
# untranspiled source straight to the browser, which is how the 2026-05-04
# incident happened: a syntax error Safari could not parse froze the entire
# page, with no build step or smoke test in between to catch it.
FROM node:22-alpine AS build

WORKDIR /app

# Dependencies are installed from the lockfile alone first, so a source-only
# change reuses the cached layer.
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund

COPY tsconfig*.json vite.config.ts index.html ./
COPY public ./public
COPY src ./src

RUN npm run build

# Fonts are vendored into the image rather than pulled from a CDN, so the
# platform stays usable on air-gapped installations.
FROM node:22-alpine AS fonts
WORKDIR /fonts
RUN npm init -y >/dev/null \
    && npm install --no-audit --no-fund @fontsource-variable/plus-jakarta-sans@5.2.8 >/dev/null

# nginx 1.29 rather than 1.27: the older tag sat on Alpine 3.21, whose openssl
# stopped receiving fixes on that branch, and the image scan went red on a CVE
# no change of ours had introduced. A base image is a dependency with a clock
# on it, and pinning one without moving it is how a build that passed in
# January fails in September having done nothing wrong.
FROM nginx:1.29-alpine

# Every security fix the distribution has published, at build time.
#
# The base image is rebuilt on its own schedule, which is not ours: on
# 2026-10-30 it carried brotli-libs 1.2.0-r0 and CVE-2026-111497 - an
# out-of-bounds write in the Brotli decoder, fixed in 1.2.1-r0 and published
# - so the gate that refuses a critical vulnerability refused an image whose
# Dockerfile had not changed. Upgrading here means the same Dockerfile can
# produce different packages on different days, which is the point: this
# image serves static files, nothing in it is pinned for a reason.
# And a build arg, because --no-cache applies to apk's index, not to Docker's
# layer cache.
#
# This line is pure text: as long as the base digest and the command are
# unchanged, Docker reuses the layer it built the first time, so the "every
# security fix published" above meant "every fix published on the day this
# host first built the image". Measured on 2026-12-30: a frontend rebuilt that
# morning carried libcrypto3 3.5.9-r0 while the repository had 3.5.10-r0 and
# busybox 1.37.0-r30 against r34 - 27 HIGH findings from a layer months old,
# produced by a build that pulled a fresh base and reported nothing wrong.
#
# Passing a date busts the cache once a day and leaves the npm layers alone,
# which is the whole reason not to build with --no-cache.
ARG APK_REFRESH=unset
RUN echo "apk refresh: ${APK_REFRESH}" && apk upgrade --no-cache

# `auto` forks one worker per host CPU. On high-density Kubernetes workers this
# can exceed the deliberately small frontend memory limit for a static site.
RUN sed -i -E 's/worker_processes[[:space:]]+auto;/worker_processes 1;/' /etc/nginx/nginx.conf

LABEL org.opencontainers.image.title="noryx-frontend"
LABEL org.opencontainers.image.description="Noryx CE frontend"

COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html

# The version the image serves, written by the build that knows it.
#
# It used to be a ConfigMap key mounted over this path, which a deployment by
# `kubectl set image` does not touch - so on 2026-10-30 the DC served this
# image at 0.76.0-ee.135 while /version.json answered ee.106, thirty releases
# behind and wrong since. The version of a served frontend is a property of
# the image; "dev" is what a build that did not say produces.
ARG NORYX_VERSION=dev
RUN printf '{"version": "%s"}\n' "$NORYX_VERSION" > /usr/share/nginx/html/version.json
COPY --from=fonts \
     /fonts/node_modules/@fontsource-variable/plus-jakarta-sans/files/plus-jakarta-sans-latin-wght-normal.woff2 \
     /usr/share/nginx/html/fonts/plus-jakarta-sans.woff2

EXPOSE 80
