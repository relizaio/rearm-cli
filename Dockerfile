FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef AS build-stage
WORKDIR /build
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
COPY ./internal/imports ./internal/imports
RUN go build ./internal/imports
COPY . .

# Formatting and vet gates, in the build so they run on every push -- CI builds
# this Dockerfile and nothing else checked either.
#
# `gofmt -l` prints the files whose formatting differs from gofmt's output, so a
# non-empty result is the failure. Written as a test on the captured output
# rather than piping to grep, because gofmt exits 0 whether or not it found
# anything: a bare `RUN gofmt -l .` would pass silently forever.
#
# This is how cmd/bear.go and cmd/oolong.go came to be unformatted in the first
# place and stayed that way long enough to churn three separate pull requests.
RUN test -z "$(gofmt -l .)" || { echo "Not gofmt-ed:"; gofmt -l .; echo "Run: gofmt -w ."; exit 1; }
RUN go vet ./...

# The rearm-client-go pin moves only through `make pin-client-go REF=...`
# (pin-rearm-client-go-script/pin-client-go.sh). Fail when the committed go.mod and go.sum are not
# what that target writes for the pinned version, so a pin edited by hand, or a
# conflict on it resolved line by line, is caught on the push. The check runs
# without .git (not in the build context) and fetches through the module proxy.
RUN sh pin-rearm-client-go-script/pin-client-go.sh --check

RUN go test ./tests
RUN go test ./internal/bomscore/...
# CBOM test fixtures: hashes, counts and rules against testdata/manifest.json (test file only).
RUN go test ./internal/cbomfixtures/...
# The TEA commands' suite: hermetic, in-process fixtures (cmd/tea_test.go).
RUN go test -count=1 -run '^TestTea' ./cmd/
RUN go test -count=1 -run '^TestCheckImages' ./cmd/
RUN go version
ARG TARGETOS
ARG TARGETARCH
# -X injects the release version into the binary itself, so `rearm version`
# inside the container reports the real version. The CDN zip path achieves
# the same by sed-ing cmd/version.go in the publish workflow; the container
# build gets VERSION only as a build-arg, which ldflags turns into the same
# result without mutating sources.
ARG VERSION=not_versioned
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -ldflags "-X github.com/relizaio/rearm/cmd.Version=$VERSION" -o ./ ./...

# Skeleton for the scratch release image: directory tree, version file and
# the apprunner account, prepared here because scratch has no shell to run
# mkdir/adduser/echo in.
ARG CI_ENV=noci
ARG GIT_COMMIT=git_commit_undefined
ARG GIT_BRANCH=git_branch_undefined
# ca-certificates-bundle is what the release stage copies: upgrade it first, so
# the shipped bundle is the fixed one (20261020-r0 dropped the two roots of the
# October 2026 eMudhra compromise) whatever the base image carried.
RUN apk upgrade --no-cache ca-certificates ca-certificates-bundle && \
    apk add --no-cache ca-certificates && \
    mkdir -p /skel/app/localdata /skel/indir /skel/outdir /skel/tmp && \
    echo "version=$VERSION" > /skel/app/version && \
    echo "commit=$GIT_COMMIT" >> /skel/app/version && \
    echo "branch=$GIT_BRANCH" >> /skel/app/version && \
    echo "apprunner:x:1000:1000:apprunner:/app:/sbin/nologin" > /skel-passwd && \
    echo "apprunner:x:1000:" > /skel-group && \
    chown -R 1000:1000 /skel

# Trust-store gate self-test (ci/trust-gate/selftest.sh): hermetic, so it gives
# the same verdicts on any store; run here because CI builds this Dockerfile and
# nothing else.
RUN apk add --no-cache openssl && sh ci/trust-gate/selftest.sh

# Trust-store gate: the toolchain and the bundle that the scratch stage ships
# must refuse the compromised eMudhra chains (ci/trust-gate/). The release stage
# copies the marker, which is what makes BuildKit build this stage.
FROM build-stage AS trust-gate
USER root
RUN apk add --no-cache curl openssl
COPY ci/trust-gate/ /gate/
RUN sh /gate/trust-gate.sh && go test -count=1 -tags trustgate -run TestTrustGate ./ci/trust-gate/ && echo "trust-gate ok $(date -u +%FT%TZ)" > /gate/ok

# The binary is fully static (CGO_ENABLED=0), so the release image carries no
# distro at all: FROM scratch removes every Alpine package finding (openssl,
# busybox) along with the shell and package manager an attacker could use.
# Everything a distro stage used to do at runtime (mkdir/adduser/echo) is
# prepared in the build stage and copied in; CA certificates come along so
# HTTPS against ReARM keeps working.
FROM scratch AS release-stage
ARG CI_ENV=noci
ARG GIT_COMMIT=git_commit_undefined
ARG GIT_BRANCH=git_branch_undefined
ARG VERSION=not_versioned
COPY --from=build-stage /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build-stage /skel-passwd /etc/passwd
COPY --from=build-stage /skel-group /etc/group
COPY --from=build-stage /skel/ /
COPY --from=build-stage --chown=1000:1000 /build/rearm /app/app
COPY --from=trust-gate /gate/ok /trust-gate-ok
USER apprunner
ENV TMPDIR=/tmp HOME=/app

LABEL git_commit=$GIT_COMMIT
LABEL git_branch=$GIT_BRANCH
LABEL ci_environment=$CI_ENV
LABEL org.opencontainers.image.version=$VERSION
LABEL org.opencontainers.image.vendor="Reliza Incorporated"
LABEL org.opencontainers.image.title="ReARM CLI"
LABEL org.opencontainers.image.source="https://github.com/relizaio/rearm-cli"
LABEL org.opencontainers.image.license="MIT"
LABEL org.opencontainers.image.url="https://rearmhq.com"
LABEL org.opencontainers.image.base.name="registry.relizahub.com/library/rearm-cli"

ENTRYPOINT ["/app/app"]