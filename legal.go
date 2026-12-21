// Package veloql holds VeloQL's license notices, embedded so release
// binaries can print them (veloql -licenses). The application is
// cmd/veloql; the importable introspection adapter is the schema package.
package veloql

import _ "embed"

// Notice is VeloQL's NOTICE file.
//
//go:embed NOTICE
var Notice string

// ThirdPartyNotices lists the software a release binary contains, each with
// its license: the embedded Neovim and every linked Go module.
//
//go:embed THIRD_PARTY_NOTICES
var ThirdPartyNotices string
