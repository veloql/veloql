//go:build veloql_release

package editor

import _ "embed"

// Written by scripts/nvim-bundle (make release); not in the repository.
//
//go:embed bundled/nvim-darwin-amd64.tar.gz
var bundledDarwinAmd64 []byte

//go:embed bundled/nvim-darwin-amd64.sha256
var bundledDarwinAmd64SHA256 string

func init() {
	bundledNeovim.archive, bundledNeovim.sha256 = bundledDarwinAmd64, bundledDarwinAmd64SHA256
}
