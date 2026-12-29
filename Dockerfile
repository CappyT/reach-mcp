# syntax=docker/dockerfile:1
FROM golang:1.26 AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOPRIVATE=github.com/CappyT/* GOFLAGS=-trimpath

# go-reddit, go-jmap, go-amazon, go-linkedin and go-instagram are private: fetch each over SSH with its
# own read-only deploy key. GitHub binds an SSH session to the first deploy key it accepts, so
# each repo gets its own host alias and key. GitHub's published host key is pinned.
RUN mkdir -p -m 0700 /root/.ssh \
 && echo "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl" > /root/.ssh/known_hosts \
 && printf 'Host github-goreddit github-gojmap github-goamazon github-golinkedin github-goinstagram\n  HostName github.com\n  User git\n  IdentitiesOnly yes\n  HostKeyAlias github.com\nHost github-goreddit\n  IdentityFile /root/.ssh/goreddit_key\nHost github-gojmap\n  IdentityFile /root/.ssh/gojmap_key\nHost github-goamazon\n  IdentityFile /root/.ssh/goamazon_key\nHost github-golinkedin\n  IdentityFile /root/.ssh/golinkedin_key\nHost github-goinstagram\n  IdentityFile /root/.ssh/goinstagram_key\n' > /root/.ssh/config \
 && git config --global url."git@github-goreddit:CappyT/go-reddit".insteadOf "https://github.com/CappyT/go-reddit" \
 && git config --global url."git@github-gojmap:CappyT/go-jmap".insteadOf "https://github.com/CappyT/go-jmap" \
 && git config --global url."git@github-goamazon:CappyT/go-amazon".insteadOf "https://github.com/CappyT/go-amazon" \
 && git config --global url."git@github-golinkedin:CappyT/go-linkedin".insteadOf "https://github.com/CappyT/go-linkedin" \
 && git config --global url."git@github-goinstagram:CappyT/go-instagram".insteadOf "https://github.com/CappyT/go-instagram"

COPY go.mod go.sum ./
# GitHub Actions secrets lose the final newline, and OpenSSH refuses a key
# without one: copy each key with a newline, and delete all of them in the same step.
RUN --mount=type=secret,id=goreddit_key,required=true \
    --mount=type=secret,id=gojmap_key,required=true \
    --mount=type=secret,id=goamazon_key,required=true \
    --mount=type=secret,id=golinkedin_key,required=true \
    --mount=type=secret,id=goinstagram_key,required=true \
    --mount=type=cache,target=/go/pkg/mod \
    for k in goreddit_key gojmap_key goamazon_key golinkedin_key goinstagram_key; do \
      install -m 0600 /dev/null /root/.ssh/$k && { cat /run/secrets/$k; echo; } > /root/.ssh/$k; \
    done \
 && go mod download \
 && rm /root/.ssh/goreddit_key /root/.ssh/gojmap_key /root/.ssh/goamazon_key /root/.ssh/golinkedin_key /root/.ssh/goinstagram_key

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -ldflags="-s -w" -o /out/reach-mcp ./cmd/reach-mcp

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/reach-mcp /reach-mcp
USER 65532:65532
ENTRYPOINT ["/reach-mcp"]
