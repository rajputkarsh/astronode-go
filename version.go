package astronode

// Version is this SDK's release. It lines up with the TypeScript and Python
// clients' version line (they are generated from the same OpenAPI document).
const Version = "1.4.0"

// sdkHeader is sent as `x-sdk` and `User-Agent` on every request.
const sdkHeader = "astronode-api-client-go/" + Version
