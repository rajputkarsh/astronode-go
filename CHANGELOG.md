# Changelog

## 1.4.0 - 2026-12-17
The first published release of the Go client, on the same version line as the TypeScript and Python clients
(`@astronode/api-client`, `astronode-api-client`).

- Covers the whole API as of this release: 134 named methods in 22 groups, including the
  per-request `ayanamsa` option, 16 Western house systems, `GET /v1/ayanamsa?at=`,
  `POST /v1/charts/image`, `POST /v1/charts/batch`, `POST /v1/kundli`, `POST /v1/reports/kundli`
  (PDF, white-label on Pro and above), `GET /v1/ascendant`, `GET /v1/tarot/cards`,
  `POST /v1/festivals` (with recurring tithi days), `POST /v1/muhurta/good-days` and
  `POST /v1/dosha/sade-sati/periods`.
- `GET /v1/reports/{id}/pdf` returns PDF bytes, not JSON, so it has no named method: download the
  PDF from the report's `pdf_url`.
- Bearer auth, per-attempt timeout, retries with server-directed backoff, typed `*APIError`,
  `WithIdempotencyKey`, and `client.Do` for any path.
