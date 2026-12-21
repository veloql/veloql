//go:build veloql_release

package editor

import _ "embed"

// Written by scripts/nvim-bundle (make release); not in the repository.
//
//go:embed bundled/nvim-linux-amd64.tar.gz
var bundledLinuxAmd64 []byte

//go:embed bundled/nvim-linux-amd64.sha256
var bundledLinuxAmd64SHA256 string

func init() {
	bundledNeovim.archive, bundledNeovim.sha256 = bundledLinuxAmd64, bundledLinuxAmd64SHA256
}
