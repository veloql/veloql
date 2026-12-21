package tui

// isRequestControl: a target or focus inside the request area (toolbar,
// panes, dividers, Composer), handled by requestAction.
func (a uiAction) isRequestControl() bool {
	switch a {
	case actRequestUrl, actRequestMethod, actRequestOperation, actRequestEnvironment, actRequestSend, actRequestOption, actRequestMethodOption,
		actRequestQuery, actRequestVariables, actRequestInputVariables, actRequestInputHeaders, actRequestVariablesHeader,
		actRequestResponse, actRequestJson, actRequestHttp, actRequestResponseDetails,
		actRequestHorizontal, actRequestVertical, actRequestSidebarDivider:
		return true
	}
	return a.isComposer()
}

// isComposer: a Composer control or divider.
func (a uiAction) isComposer() bool {
	switch a {
	case actRequestComposer, actRequestComposerToggle, actRequestComposerRefresh, actRequestComposerInfo,
		actRequestComposerInfoToggle, actRequestComposerInfoDivider, actRequestComposerDivider:
		return true
	}
	return false
}

// isEditorPane: the focus of a native editor pane.
func (a uiAction) isEditorPane() bool { return editorPaneName(a) != "" }

// isWorkspaceItem: a target on a workspace row rather than a tab.
func (a uiAction) isWorkspaceItem() bool {
	switch a {
	case actWorkspace, actWorkspaceMenu, actWorkspacePrev, actWorkspaceNext:
		return true
	}
	return false
}

// uiActionNamed is the action a saved name stands for, or actNone.
func uiActionNamed(name string) uiAction {
	for a, n := range uiActionNames {
		if n == name {
			return uiAction(a)
		}
	}
	return actNone
}
