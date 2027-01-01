# syntax=docker/dockerfile:1
FROM golang:1.26 AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOPRIVATE=github.com/CappyT/* GOFLAGS=-trimpath

COPY go.mod go.sum ./
# The go-* libraries of CappyT are private: fetch each over SSH with its own read-only deploy key.
# GitHub binds an SSH session to the first deploy key it accepts, so each repo gets its own host
# alias and key. GitHub's published host key is pinned.
# GitHub Actions secrets lose the final newline, and OpenSSH refuses a key
# without one: copy each key with a newline, and delete all of them in the same step.
RUN --mount=type=secret,id=goreddit_key,required=true \
    --mount=type=secret,id=gojmap_key,required=true \
    --mount=type=secret,id=goamazon_key,required=true \
    --mount=type=secret,id=golinkedin_key,required=true \
    --mount=type=secret,id=goinstagram_key,required=true \
    --mount=type=secret,id=gotwitter_key,required=true \
    --mount=type=secret,id=goyoutube_key,required=true \
    --mount=type=secret,id=gotelegram_key,required=true \
    --mount=type=cache,target=/go/pkg/mod \
    set -e; \
    mkdir -p -m 0700 /root/.ssh; \
    echo "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl" > /root/.ssh/known_hosts; \
    printf 'Host github-go*\n  HostName github.com\n  User git\n  IdentitiesOnly yes\n  HostKeyAlias github.com\n' > /root/.ssh/config; \
    for name in reddit jmap amazon linkedin instagram twitter youtube telegram; do \
      key=/root/.ssh/go${name}_key; \
      install -m 0600 /dev/null $key; \
      cat /run/secrets/go${name}_key > $key; \
      echo >> $key; \
      printf 'Host github-go%s\n  IdentityFile %s\n' $name $key >> /root/.ssh/config; \
      git config --global url."git@github-go$name:CappyT/go-$name".insteadOf "https://github.com/CappyT/go-$name"; \
    done; \
    go mod download; \
    rm /root/.ssh/go*_key

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -ldflags="-s -w" -o /out/reach-mcp ./cmd/reach-mcp

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/reach-mcp /reach-mcp
USER 65532:65532
ENTRYPOINT ["/reach-mcp"]
