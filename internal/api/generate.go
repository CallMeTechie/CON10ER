// Package api contains the HTTP types and server interface generated from
// api/openapi.yaml. Do not edit api.gen.go by hand; run `go generate ./...`.
package api

import _ "embed"

//go:generate go tool oapi-codegen -config oapi-codegen.yaml ../../api/openapi.yaml
//go:generate go run ./opsgen ../../api/openapi.yaml ops.gen.json

// OperationsJSON lists the operations of the API with their parameters and
// request body schemas (see opsgen).
//
//go:embed ops.gen.json
var OperationsJSON []byte
