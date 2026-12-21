//go:build veloql_release

package editor

import _ "embed"

// Written by scripts/nvim-bundle (make release); not in the repository.
//
//go:embed bundled/nvim-darwin-arm64.tar.gz
var bundledDarwinArm64 []byte

//go:embed bundled/nvim-darwin-arm64.sha256
var bundledDarwinArm64SHA256 string

func init() {
	bundledNeovim.archive, bundledNeovim.sha256 = bundledDarwinArm64, bundledDarwinArm64SHA256
}
