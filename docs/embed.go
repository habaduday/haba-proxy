package docs

import _ "embed"

// OpenapiYML holds the embedded OpenAPI specification.
//
//go:embed openapi/openapi.yml
var OpenapiYML []byte
