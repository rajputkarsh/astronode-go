# AstroNode Go client

The official Go client for the [AstroNode](https://www.astronode.dev) astrology API: Vedic and
Western charts, dashas, doshas, panchang, KP, numerology, compatibility and more. Every one of the
API's operations is a named method, generated from the published OpenAPI document. Standard library
only; Go 1.22 or newer.

```bash
go get github.com/rajputkarsh/astronode-go
```

## Quickstart

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	astronode "github.com/rajputkarsh/astronode-go"
)

func main() {
	client, err := astronode.NewClient(astronode.Config{
		APIKey:  os.Getenv("ASTRONODE_API_KEY"),
		BaseURL: astronode.DefaultBaseURL,
	})
	if err != nil {
		log.Fatal(err)
	}

	res, err := client.Charts.Birth(context.Background(), map[string]any{
		"date": "1993-07-04", "time": "09:27:11",
		"tz_offset_minutes": 330, "lat": 31.7473, "lng": 77.7754,
	})
	if err != nil {
		log.Fatal(err)
	}

	var chart struct {
		Ascendant struct {
			Sign string `json:"sign"`
		} `json:"ascendant"`
	}
	if err := res.Decode(&chart); err != nil {
		log.Fatal(err)
	}
	fmt.Println("Ascendant:", chart.Ascendant.Sign, "request", res.RequestID)
}
```

Methods are grouped by API area and named after the path, as in the TypeScript and Python SDKs:

| Endpoint | Go |
| --- | --- |
| `POST /v1/charts/birth` | `client.Charts.Birth(ctx, body)` |
| `POST /v1/kundli` | `client.Charts.Kundli(ctx, body)` |
| `POST /v1/dosha/sade-sati` | `client.Doshas.SadeSati(ctx, body)` |
| `GET /v1/horoscope/daily/{sign}` | `client.Horoscope.Daily(ctx, "Aries", astronode.WithQuery("date", "2026-12-17"))` |
| `GET /v1/reports/{id}` | `client.Reports.Get(ctx, id)` |

Path parameters are positional strings (escaped for you). Query parameters go in
`astronode.WithQuery(key, value)`; each method's doc comment lists the ones its endpoint takes.

**Bodies** are any value `encoding/json` can marshal: a `map[string]any` or your own struct. The
SDK does not generate request structs: the API's schemas (OpenAPI 3.1, unions and per-endpoint
options) would make large, brittle types, and the server validates every body and answers with a
precise `VALIDATION_ERROR`. **Responses** come back as a `*Response` envelope; `Decode(&v)`
unmarshals its `data` into your type, and `RequestID`, `Interpretation`, `Meta`, `StatusCode`,
`Header` and the raw `Body` are all there.

## Errors

```go
res, err := client.Charts.Birth(ctx, body)
var apiErr *astronode.APIError
switch {
case errors.As(err, &apiErr) && apiErr.IsRateLimited():
	// apiErr.Code is RATE_LIMITED or QUOTA_EXCEEDED; apiErr.RetryAfter says how long to wait.
case errors.As(err, &apiErr) && apiErr.IsValidationError():
	fmt.Println(apiErr.Message, string(apiErr.Details))
case err != nil:
	// *astronode.ConnectionError, *astronode.TimeoutError, or the context's error.
}
```

`APIError` carries `Status`, `Code` (stable - switch on it, never on `Message`), `Message`,
`RequestID` (quote it to support) and the undecoded `Details`. A response without the error
envelope (a proxy's HTML page, say) becomes `Code` `HTTP_<status>`.

## Retries, timeouts and idempotency

- Each attempt times out after `Config.Timeout` (default 30s); cancel the whole call with your
  context.
- `429`, `500`, `502`, `503`, `504`, timeouts and network errors are retried up to
  `Config.MaxRetries` times (default 2; `astronode.Int(0)` turns retries off). The client waits as
  long as `Retry-After` or `x-ratelimit-reset` asks, else 250 ms, 500 ms, ... with jitter, capped at
  10 s. Other `4xx` are never retried.
- Per call: `astronode.WithTimeout(d)`, `astronode.WithMaxRetries(n)`, `astronode.WithHeader(k, v)`.
- `astronode.WithIdempotencyKey(key)` makes a repeated or retried request run (and count) once.
  `POST /v1/charts/batch` counts one call per chart, so give batches a key.

## Endpoints added after this release

`client.Do` calls any path and returns the same `*Response`:

```go
res, err := client.Do(ctx, "POST", "/v1/some-new-endpoint", body)
spec, err := client.Do(ctx, "GET", "/v1/openapi.json", nil) // not an envelope: read spec.Body
```

## Development

The source lives in the AstroNode monorepo at `sdks/go` and is mirrored to
`github.com/rajputkarsh/astronode-go`, which is what `go get` fetches. The module path is set in
`go.mod` (and in this README); change both if the mirror moves.

```bash
go run ./internal/gen          # regenerate operations_gen.go from openapi.json
go run ./internal/gen -check   # fail if it is stale
go test ./...                  # unit tests (no network)
ASTRONODE_BASE_URL=http://127.0.0.1:4021 ASTRONODE_API_KEY_FILE=/path/to/key go test -run TestLive .
```

`openapi.json` is a copy of the monorepo's `specs/api.openapi.json`, refreshed by
`scripts/regen-sdks.sh`.

### Releasing

Go modules are published by git tag on the public mirror; there is no registry upload.

1. In the monorepo: bump `Version` in `version.go`, add a `CHANGELOG.md` entry, run the generator
   check and `go test ./...`, commit.
2. Copy the directory to the mirror (its root is this directory), commit there, then tag and push:

   ```bash
   rsync -a --delete --exclude .git sdks/go/ ../astronode-go/
   cd ../astronode-go && git add -A && git commit -m "v1.3.0" && git tag v1.3.0 && git push origin main v1.3.0
   ```

3. Optional: ask the proxy to index it now - `GOPROXY=proxy.golang.org go list -m github.com/rajputkarsh/astronode-go@v1.3.0`.
   pkg.go.dev picks it up from the proxy.

A `v2.0.0` or later would need the `/v2` module path suffix; stay on `v1` for compatible changes.

## License

MIT
