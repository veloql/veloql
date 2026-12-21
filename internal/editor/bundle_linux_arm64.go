//go:build veloql_release

package editor

import _ "embed"

// Written by scripts/nvim-bundle (make release); not in the repository.
//
//go:embed bundled/nvim-linux-arm64.tar.gz
var bundledLinuxArm64 []byte

//go:embed bundled/nvim-linux-arm64.sha256
var bundledLinuxArm64SHA256 string

func init() {
	bundledNeovim.archive, bundledNeovim.sha256 = bundledLinuxArm64, bundledLinuxArm64SHA256
}
