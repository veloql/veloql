package tui

// theme holds every color the host draws, as truecolor hex. The values are
// the accepted palette (docs/spec.md) and never change; U7's
// 256-color ramp (ansi256Ramp) maps each of them for terminals without
// truecolor.
type theme struct {
	background, sidebarBackground, sectionBackground string
	focusedRegionBackground, focusedTabBackground    string
	tabBackground, panelBackground                   string
	foreground, secondary, divider, selection, blue  string
	nameField                                        string // name field and request inputs
	dialogSelection                                  string // selected row or tab in a dialog
	focusedCancel                                    string // a focused Cancel button
	fieldBorder                                      string // an unfocused field underline
	hint                                             string // disabled menu rows
	dialogBorder                                     string // modal borders
	onAccent                                         string // text on the accent, the selected tab
	onAccentButton                                   string // text on the accent, a primary button
	errorText                                        string // URL, binding and request errors
	nameError                                        string // the name dialog's error
}

var colors = theme{
	background:              "#111214",
	sidebarBackground:       "#111214",
	sectionBackground:       "#111214",
	focusedRegionBackground: "#15171C",
	focusedTabBackground:    "#323242",
	tabBackground:           "#303040",
	panelBackground:         "#1B1D28",
	foreground:              "#D4D7DF",
	secondary:               "#84899B",
	divider:                 "#282A39",
	selection:               "#222132",
	blue:                    "#8BB7FA",
	nameField:               "#292C3C",
	dialogSelection:         "#343649",
	focusedCancel:           "#36394B",
	fieldBorder:             "#45495E",
	hint:                    "#5D6275",
	dialogBorder:            "#64697C",
	onAccent:                "#131A27",
	onAccentButton:          "#141A29",
	errorText:               "#E6A39E",
	nameError:               "#F3A3A3",
}

// The truecolor palette is accepted and never changes. Terminals limited to 256
// colors quantize several of its neighbors to the same index (both tab states
// became 237, the focused region and dialog panel 234, selection and divider
// 17), so focus cues vanished. In that profile each palette color is drawn from
// this explicit ramp instead. The gray entries keep the palette's luminance
// order, one step per distinct role.
var ansi256Ramp = map[string]string{
	colors.background:              "233", // background, sidebar and section
	colors.focusedRegionBackground: "234", // focused region
	colors.panelBackground:         "235", // dialog panel
	colors.selection:               "236", // selection
	colors.divider:                 "237", // divider
	colors.nameField:               "237", // name field
	colors.tabBackground:           "238", // tab, unfocused region
	colors.focusedTabBackground:    "239", // tab, focused region
	colors.dialogSelection:         "240", // dialog selection
	colors.focusedCancel:           "240", // focused cancel button
	colors.fieldBorder:             "240", // field border
	colors.hint:                    "60",  // hint text
	colors.dialogBorder:            "60",  // dialog border
	colors.secondary:               "103", // secondary text
	colors.foreground:              "188", // foreground
	colors.blue:                    "111", // accent
	colors.onAccent:                "233", // text on accent
	colors.onAccentButton:          "233", // text on accent
	colors.errorText:               "217", // error text
	colors.nameError:               "217", // error text
}

// menuCommand is what a context-menu row does to its workspace or tab.
type menuCommand uint8

const (
	menuRename menuCommand = iota
	menuMovePrevious
	menuMoveNext
	menuDuplicate
	menuClose
)

// menuItem is one context-menu row: its label for a workspace and for a tab,
// and the hit action it paints (prefixed by "workspace" or "tab").
type menuItem struct {
	command                    menuCommand
	workspaceLabel, tabLabel   string
	workspaceAction, tabAction uiAction
	keys                       []string // command IDs, first with a key wins
}

// contextMenuItems are the rows of the workspace and tab context menu, in
// order. Moves are disabled at the ends of the list.
var contextMenuItems = []menuItem{
	{menuRename, "Rename", "Rename", actRenameWorkspace, actRenameTab, []string{"rename_item_f2", "rename_item"}},
	{menuMovePrevious, "Move up", "Move left", actWorkspacePrev, actTabPrev, []string{"move_earlier"}},
	{menuMoveNext, "Move down", "Move right", actWorkspaceNext, actTabNext, []string{"move_later"}},
	{menuDuplicate, "Duplicate workspace", "Duplicate tab", actDuplicateWorkspace, actDuplicateTab, nil},
	{menuClose, "Close", "Close", actRemoveWorkspace, actRemoveTab, []string{"close_item_ctrl_w", "close_item"}},
}
