# Codespaces / Dev Containers image for the course: Go 1.26.11 exactly and
# golangci-lint v2.15.0, the same pins as docs/setup.md. Both downloads are
# checked against their published SHA-256 sums.
FROM mcr.microsoft.com/devcontainers/base:ubuntu-24.04

ARG TARGETARCH
ARG GO_VERSION=1.26.11
ARG GO_SHA256_amd64=9849f4e04ee35303714e34fbc3ac8ab44ea3e448a95aa182f91e3b9b79c710ec
ARG GO_SHA256_arm64=6c2f29b458b5add0835f18b776f69c8881a6d88428f1484a6da55755e620757e
ARG LINT_VERSION=2.15.0
ARG LINT_SHA256_amd64=9b7fe6a6bf6334b98decf8d86b11415ea7889afdabdd1959fdce23af2a9ebcea
ARG LINT_SHA256_arm64=b4d8f17068b35ee6060cc2f69a16fb48740d706fbba81661c318649c114a6998

RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      postgresql-client redis-tools python3-venv make graphviz \
 && rm -rf /var/lib/apt/lists/*

RUN set -eux; \
    arch="${TARGETARCH:-amd64}"; \
    case "$arch" in amd64) go_sha="$GO_SHA256_amd64"; lint_sha="$LINT_SHA256_amd64" ;; \
                    arm64) go_sha="$GO_SHA256_arm64"; lint_sha="$LINT_SHA256_arm64" ;; \
                    *) echo "unsupported arch $arch" >&2; exit 1 ;; esac; \
    cd /tmp; \
    curl -fsSLo go.tgz "https://go.dev/dl/go${GO_VERSION}.linux-${arch}.tar.gz"; \
    echo "${go_sha}  go.tgz" | sha256sum -c -; \
    tar -C /usr/local -xzf go.tgz; rm go.tgz; \
    curl -fsSLo lint.tgz "https://github.com/golangci/golangci-lint/releases/download/v${LINT_VERSION}/golangci-lint-${LINT_VERSION}-linux-${arch}.tar.gz"; \
    echo "${lint_sha}  lint.tgz" | sha256sum -c -; \
    tar -xzf lint.tgz; mv "golangci-lint-${LINT_VERSION}-linux-${arch}/golangci-lint" /usr/local/bin/; \
    rm -rf lint.tgz golangci-lint-*

ENV PATH=/usr/local/go/bin:/home/vscode/go/bin:$PATH \
    GOTOOLCHAIN=go1.26.11
