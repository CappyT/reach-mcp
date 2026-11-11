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
RUN --mount=type=secret,id=goreddit_key,required=true \
    --mount=type=cache,target=/go/pkg/mod \
    GIT_SSH_COMMAND="ssh -i /run/secrets/goreddit_key -o IdentitiesOnly=yes" go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -ldflags="-s -w" -o /out/reach-mcp ./cmd/reach-mcp

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/reach-mcp /reach-mcp
USER 65532:65532
ENTRYPOINT ["/reach-mcp"]
