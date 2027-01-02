# edgar-api

Go service in Edgar Pipeline that lets clients outside the cluster read filing
data. It checks an API key, forwards the request to `edgar-store`, and returns
the response unchanged.

`edgar-store` doesn't serve the filing endpoints yet. Until it does, they
return its 404.

## Endpoints

| Endpoint | API key | Returns |
|---|---|---|
| `GET /api/v1/filings` | Yes | A page of filings |
| `GET /api/v1/filings/{accession_number}` | Yes | One filing |
| `GET /healthz` | No | 200 if the process is up |
| `GET /readyz` | No | 200 if `edgar-store`'s `/healthz` returns 200, otherwise 503 |

`edgar-store` defines the filters and response format. Its errors are passed
through too, such as a 404 for an unknown filing.

`edgar-api` adds these responses, with the reason in `detail`:

| Status | Meaning |
|---|---|
| 401 | The API key is missing or invalid |
| 404 | The path isn't one of the endpoints above |
| 405 | The method isn't `GET` |
| 503 | `edgar-store` is unavailable |

## Configuration

| Variable | Default | Description |
|---|---|---|
| `API_KEY_HASHES` | Required | Comma-separated `name=<SHA-256 hex>` entries, one per client |
| `EDGAR_STORE_URL` | `http://edgar-store-svc:8000` | Base URL of `edgar-store` |
| `LISTEN_ADDRESS` | `:8000` | Address to listen on |

## Run locally

Requires the Go version in `go.mod`, or newer.

```bash
key=$(openssl rand -base64 32)
hash=$(printf %s "$key" | sha256sum | cut -d ' ' -f 1)
echo "$key"

API_KEY_HASHES="my-laptop=$hash" EDGAR_STORE_URL=http://localhost:8001 go run .
```

In another terminal, with the key that was printed:

```bash
curl localhost:8000/healthz
curl -H "Authorization: Bearer <key>" localhost:8000/api/v1/filings
```

## Manage API keys

- **Add a client:** create a key and hash as above. Add `name=<hash>` to
  `API_KEY_HASHES` and give the key to the client. Only the hash is
  configured, so a lost key can only be replaced.
- **Revoke a client:** remove its entry.

Restart `edgar-api` after either change.

## Test

```bash
go build ./... && go vet ./... && go test ./... -v
```
