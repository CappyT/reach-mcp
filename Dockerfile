# syntax=docker/dockerfile:1
FROM golang:1.26 AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOPRIVATE=github.com/CappyT/* GOFLAGS=-trimpath

# go-reddit is private: fetch it over SSH with the read-only deploy key that
# the build secret goreddit_key holds. GitHub's published host key is pinned.
RUN mkdir -p -m 0700 /root/.ssh \
 && echo "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl" > /root/.ssh/known_hosts \
 && git config --global url."git@github.com:CappyT/".insteadOf "https://github.com/CappyT/"

COPY go.mod go.sum ./
# GitHub Actions secrets lose the final newline, and OpenSSH refuses a key
# without one: copy the key with a newline, and delete it in the same step.
RUN --mount=type=secret,id=goreddit_key,required=true \
    --mount=type=cache,target=/go/pkg/mod \
    install -m 0600 /dev/null /root/.ssh/goreddit_key \
 && { cat /run/secrets/goreddit_key; echo; } > /root/.ssh/goreddit_key \
 && GIT_SSH_COMMAND="ssh -i /root/.ssh/goreddit_key -o IdentitiesOnly=yes" go mod download \
 && rm /root/.ssh/goreddit_key

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -ldflags="-s -w" -o /out/reach-mcp ./cmd/reach-mcp

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/reach-mcp /reach-mcp
USER 65532:65532
ENTRYPOINT ["/reach-mcp"]
