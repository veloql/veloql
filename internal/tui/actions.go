package tui

// uiAction names what a painted target does when it is clicked, and which
// control holds content focus (a focused control is named by its target).
// uiActionNames is the one table of their names, for status text and tests.
type uiAction uint8

func (a uiAction) String() string {
	if int(a) < len(uiActionNames) {
		return uiActionNames[a]
	}
	return "unknown"
}

const (
	actNone uiAction = iota
	actEditorEnvironments
	actEditorQuery
	actEditorVariables
	actEditorHeaders
	actEditorResponse
	actRenameWorkspace
	actRenameTab
	actWorkspacePrev
	actTabPrev
	actWorkspaceNext
	actTabNext
	actDuplicateWorkspace
	actDuplicateTab
	actRemoveWorkspace
	actRemoveTab
	actRequestUrl
	actRequestComposer
	actRequestComposerInfo
	actRequestComposerInfoDivider
	actRequestComposerDivider
	actRequestComposerToggle
	actRequestComposerRefresh
	actRequestComposerInfoToggle
	actBindingsList
	actBindingsSearch
	actBindingsSection
	actBindingsRow
	actBindingsSave
	actBindingsTest
	actBindingsClose
	actRequestOperation
	actEnvironmentOption
	actEnvironmentClose
	actRequestEnvironment
	actHelpLayout
	actHelpStart
	actHelpPage
	actRequestSend
	actRequestVariables
	actSave
	actCancel
	actNameInput
	actSidebarResize
	actRequestVariablesHeader
	actPaletteOption
	actRequestHorizontal
	actRequestVertical
	actResponseDetails
	actTab
	actRename
	actScrollRight
	actScrollDown
	actWorkspace
	actWorkspaceMenu
	actTabMenu
	actNewWorkspace
	actNewTab
	actRequestInputVariables
	actRequestInputHeaders
	actRequestMethod
	actRequestQuery
	actRequestResponse
	actRequestJson
	actRequestHttp
	actRequestOption
	actRequestMethodOption
	actRequestSidebarDivider
	actScrollLeft
	actSidebarToggle
	actScrollUp
	actRequestResponseDetails
	actHelp
	actCloseHelp
	actFooterItem
)

var uiActionNames = [...]string{
	actNone:                       "",
	actEditorEnvironments:         "editor-environments",
	actEditorQuery:                "editor-query",
	actEditorVariables:            "editor-variables",
	actEditorHeaders:              "editor-headers",
	actEditorResponse:             "editor-response",
	actRenameWorkspace:            "rename-workspace",
	actRenameTab:                  "rename-tab",
	actWorkspacePrev:              "workspace-prev",
	actTabPrev:                    "tab-prev",
	actWorkspaceNext:              "workspace-next",
	actTabNext:                    "tab-next",
	actDuplicateWorkspace:         "duplicate-workspace",
	actDuplicateTab:               "duplicate-tab",
	actRemoveWorkspace:            "remove-workspace",
	actRemoveTab:                  "remove-tab",
	actRequestUrl:                 "request-url",
	actRequestComposer:            "request-composer",
	actRequestComposerInfo:        "request-composer-info",
	actRequestComposerInfoDivider: "request-composer-info-divider",
	actRequestComposerDivider:     "request-composer-divider",
	actRequestComposerToggle:      "request-composer-toggle",
	actRequestComposerRefresh:     "request-composer-refresh",
	actRequestComposerInfoToggle:  "request-composer-info-toggle",
	actBindingsList:               "bindings-list",
	actBindingsSearch:             "bindings-search",
	actBindingsSection:            "bindings-section",
	actBindingsRow:                "bindings-row",
	actBindingsSave:               "bindings-save",
	actBindingsTest:               "bindings-test",
	actBindingsClose:              "bindings-close",
	actRequestOperation:           "request-operation",
	actEnvironmentOption:          "environment-option",
	actEnvironmentClose:           "environment-close",
	actRequestEnvironment:         "request-environment",
	actHelpLayout:                 "help-layout",
	actHelpStart:                  "help-start",
	actHelpPage:                   "help-page",
	actRequestSend:                "request-send",
	actRequestVariables:           "request-variables",
	actSave:                       "save",
	actCancel:                     "cancel",
	actNameInput:                  "name-input",
	actSidebarResize:              "sidebar-resize",
	actRequestVariablesHeader:     "request-variables-header",
	actPaletteOption:              "palette-option",
	actRequestHorizontal:          "request-horizontal",
	actRequestVertical:            "request-vertical",
	actResponseDetails:            "response-details",
	actTab:                        "tab",
	actRename:                     "rename",
	actScrollRight:                "scroll-right",
	actScrollDown:                 "scroll-down",
	actWorkspace:                  "workspace",
	actWorkspaceMenu:              "workspace-menu",
	actTabMenu:                    "tab-menu",
	actNewWorkspace:               "new-workspace",
	actNewTab:                     "new-tab",
	actRequestInputVariables:      "request-input-variables",
	actRequestInputHeaders:        "request-input-headers",
	actRequestMethod:              "request-method",
	actRequestQuery:               "request-query",
	actRequestResponse:            "request-response",
	actRequestJson:                "request-json",
	actRequestHttp:                "request-http",
	actRequestOption:              "request-option",
	actRequestMethodOption:        "request-method-option",
	actRequestSidebarDivider:      "request-sidebar-divider",
	actScrollLeft:                 "scroll-left",
	actSidebarToggle:              "sidebar-toggle",
	actScrollUp:                   "scroll-up",
	actRequestResponseDetails:     "request-response-details",
	actHelp:                       "help",
	actCloseHelp:                  "close-help",
	actFooterItem:                 "footer-item",
}
