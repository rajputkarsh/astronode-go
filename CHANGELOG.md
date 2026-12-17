# Changelog

## 1.3.0 - unreleased

First release of the Go client, on the same version line as the TypeScript and Python clients
(`@astronode/api-client`, `astronode-api-client`).

- 127 named methods, one per API operation, grouped by area (`client.Charts.Birth`, ...), generated
  from the OpenAPI document. Includes `client.Charts.Image`, `client.Charts.Batch` and
  `client.Charts.Kundli`.
- Bearer auth, per-attempt timeout, retries with server-directed backoff, typed `*APIError`,
  `WithIdempotencyKey`, and `client.Do` for any path.
