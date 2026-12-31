# edgar-api

@../edgar-docs/project-context.md

## Commands
- Check before a PR: `go build ./... && go vet ./... && go test ./... -v`

## This repo
- Forward only `GET` requests, and only to the paths listed in ADR-0012.
- Remove the `Authorization` header before forwarding to `edgar-store`.
- Return `edgar-store` responses unchanged. Don't parse or validate filing
  data here.
- Never log an API key or its hash. Log the client's name.
- `/healthz` and `/readyz` don't require an API key.
- Prefer the standard library. `net/http/httputil` covers forwarding, and
  `httptest` can stand in for `edgar-store`, which doesn't exist yet.
- Relevant ADRs: 0011, 0012, 0013.
