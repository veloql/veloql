package editor

import (
	"embed"
	"io/fs"
)

// The editor profile VeloQL owns: Neovim loads init.lua with -u, and init.lua
// loads host.lua (the host API) from the same directory.

//go:embed neovim/init.lua
var Profile []byte

//go:embed neovim/host.lua
var HostAPI []byte

// The profile's modules: init.lua requires them from lua/veloql
// beside itself.
//
//go:embed neovim/lua/veloql/*.lua
var modules embed.FS

// ProfileFiles maps every file of the profile, by its path relative to the
// profile's directory, to its content.
func ProfileFiles() map[string][]byte {
	files := map[string][]byte{"init.lua": Profile, "host.lua": HostAPI}
	entries, _ := fs.ReadDir(modules, "neovim/lua/veloql")
	for _, e := range entries {
		data, _ := modules.ReadFile("neovim/lua/veloql/" + e.Name())
		files["lua/veloql/"+e.Name()] = data
	}
	return files
}
