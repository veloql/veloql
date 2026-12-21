.PHONY: t t-novet test check vet race integration integration-build integration-build-tui integration-build-race integration-1 integration-2 integration-3 integration-4 integration-5 integration-6 integration-7 integration-8 integration-9 integration-10 integration-native integration-race integration-tail e2e e2e-journeys e2e-serial perf build run setup-editor release check-release notices screenshot formula

# Every save: no Neovim process. Real-editor tests skip themselves under -short.
t:
	go test -short ./...

# Before commit: the fast tier plus vet. Allocation budgets and cell-level frame
# assertions are ordinary tests in the fast tier.
# go test runs a vet subset itself; check runs the full vet beside it, so the
# test run skips its own copy.
# Limits (2026-11-05): user+sys CPU at most 32 s, serial phase at most 1 s.
check:
	$(MAKE) -j2 t-novet vet

t-novet:
	GOGC=200 go test -short -vet=off ./...

vet:
	go vet ./...

race:
	go test -short -race ./...

# Before merge: user journeys on one shared real Neovim, in a virtual terminal.
# TestNativeEditorInOneLaunch runs in make integration, not here.
# The fake-based timed host-drain tests run here too: serially, with nothing else
# in the process (the churn runs in another process beside it), which gives
# their limits better timing isolation than make check.
# Limit (2026-11-05): at most 40 s of go test time, journeys, drains and the
# churn; with the steps side by side, the slower of the two.
E2E_TIMED = TestEnvironmentFreshnessReadDelaysInputByLessThanAFrame|TestHostComposerPaneResizeLatency|TestHostDrainsComposerPaneResize|TestHostDrainsDividerDrag|TestHostDrainsWheelSwipe|TestHostDrainsWheelSwipeWithComposer
# Tests on their own real Neovim, in their own process beside the journeys
# (make -j2): the short resource churn guards "release disposed buffers,
# clients ..." and waits for the language service to start, so it cannot share
# the journeys' process; side by side, its start overlaps the journeys.
E2E_SERIAL = TestEditorResourceChurn
# The two steps run side by side, so the churn's language-service start
# overlaps the journeys; each is its own process with its own Neovim.
e2e:
	$(MAKE) -j2 e2e-journeys e2e-serial

e2e-journeys:
	GOGC=200 VELOQL_E2E=1 go test -count=1 -run '^(TestJourney|$(E2E_TIMED))' ./internal/tui

e2e-serial:
	GOGC=200 VELOQL_E2E=1 go test -count=1 -run '^($(E2E_SERIAL))$$' ./internal/tui

# Before merge: the tests that need real Neovim state (undo and checkpoints,
# redraws, highlight colors, native cursors, the resolver preview). Each starts
# its own Neovim and sets process environment, so they cannot run in parallel
# inside one process; ten shards of this named list run as separate processes
# instead, beside the native-editor journey on the shared Neovim.
# TestEveryNeovimTestHasAGate checks the list against the source: add a test
# here when it uses editorUsabilityFixture and has no fake counterpart.
INTEGRATION_1 = TestGuardedCallReturnsAtTheDeadlineWhenNeovimIsBusy|TestDuplicateCopiesLiveDocumentsIndependently|TestEditorDeferredComposerApplyLeavesNoTransaction|TestEditorGPrefixSurvivesACommittedResponse|TestEditorOperationSelectorLiveDocument|TestEditorResponseNavigation|TestEnvironmentResolverHeaderTextRulesAndLiveEdits|TestRequestCancellationAndLateResults|TestEditorClickEndsALiteralReplace|TestEditorClosingBracketStepsOverAfterAString|TestEditorRowsPastTheEndAreBlank|TestReadOnlyDialogsDropTheEditorChrome|TestSheetMarksReachTheDocument|TestEnvironmentEditorShowsItsStateAndTheWorkspacesEnvironment
INTEGRATION_2 = TestGuardedCallReturnsAtTheDeadlineWhenNeovimIsStopped|TestEditorLiteralInsertSurvivesBlur|TestEditorTestReadsWaitOutABriefPendingCommand|TestEditorUndoRecoveryRequiresMatchingCheckpoint|TestEnvironmentResolverToggleAtEveryUseInBothModes|TestHeaderDuplicateSendMakesNoHTTPCalls|TestPreviousResponseLoadFailureDoesNotCancelNewAttempt|TestResponseNativeStagingFailureKeepsCommittedPair|TestEditorPasteWhileHeldIsRefused|TestEditorWipeDetachesALanguageServerStartedAfterARestart
INTEGRATION_3 = TestComposerRejectsEndpointChangedDuringTransaction|TestEditorTokensMatchStockSyntax|TestEditorPanesDrawTokenColors|TestEditorCheckpointFailureKeepsOwnerAndRetries|TestEditorHeaderDiagnosticsHaveSingleSemanticOwner|TestEditorResizeWithAPendingGPrefix|TestEditorSaveRecreatesMissingSourceAndMetadata|TestEditorWheelCursorDoesNotPublishComposerSelection|TestHeldWorkspaceSelectionWhileNativeActivationBlocked|TestPreparedResponsesRemainBoundedBeforePaneInstall|TestEditorHoldingStatusSurvivesReadyActions|TestEditorSendWhileHeldIsRefused|TestEditorLargeDocumentAutosavesWhenTypingPauses|TestEditorStartDrawsBeforeNeovimIsReady
INTEGRATION_4 = TestAsyncComposerFormatterFailurePreservesGeneratedText|TestCloseStopsLanguageServerBeforeInitialization|TestComposerEditKeepsOperationContextAfterQueryScroll|TestEditorCloseLastWorkspacePreservesPreferences|TestEditorForwardedKeyReusesOnlyUnchangedView|TestEditorQuitTwiceLeavesAPendingInsertKey|TestEditorWheelReusesOnlyUnchangedView|TestInactiveResponsePreparesBothViewsBeforeDisplay|TestEditorCommentWhileHeldIsRefused|TestEditorDeferredComposerCommitUpdatesTheComposer|TestEditorSendSavesAPendingLargeDocument
INTEGRATION_5 = TestActivationHeadersExpireBeforeLaterEdits|TestComposerReloadsAfterDroppingDifferentEndpoint|TestEditorAutosaveDefersUndoFileUntilCheckpoint|TestEditorExplicitSaveCheckpointsWithoutCancellingRequest|TestEditorIdenticalHeadersStateStillValidatesLiveText|TestEditorInsertCtrlVAcrossATabSwitchTakesTheNextKey|TestEditorNativeWriteCheckpointsBufferedAutosave|TestEditorOversizedInactiveEvicted|TestResponseAttemptKeepsPreviousPairOnFailure|TestEditorDeferredCloseReleaseKeepsTheEditAndClosesTheTab|TestDesktopKeysApplyInOrderBehindAPendingDeferral
INTEGRATION_6 = TestAsyncFormattingCloseDoesNotApplyToReopenedBuffer|TestAsynchronousResponsePreparationFailureAndRetry|TestComposerCanEditEquivalentEndpointSpelling|TestComposerEditsRevealOffscreenChangesWithoutTakingFocus|TestComposerArgumentRowKeepsFocus|TestEditorAutosaveKeepsRedoAcrossMatchingCheckpoint|TestEditorRepeatedDisposalReleasesOwnedResources|TestEditorRepeatedLineSelection|TestEditorResidencyLRUUndoViewAndReadonly|TestEnvironmentResolverValuesFollowContextAndNeverChangeDocuments|TestResponseLoadFailureAfterCommitRecoversOnRestart|TestEditorHostEditsActOnlyOnTheirTargetDocument
INTEGRATION_7 = TestAsyncComposerFinalOnlyUndoAndGuards|TestComposerCanEditAfterRefreshingEnvironmentEndpoint|TestComposerEditsNativeBuffersAndUndo|TestEditorCloseReleaseFailureKeepsOwnersRetryable|TestEditorJSONCCommentShortcut|TestEditorKeysAfterADeferredFocusReachTheFocusedPane|TestEditorNativeEditAndAutosaveShareQueryText|TestEditorTabSwitchDuringAPendingCount|TestFirstResponseReplacesLegacyFilesAndRecovers|TestUnchangedHeaderDiagnosticsDoNotRepublishState|TestEditorCopyAsCurlAndRequestHistory|TestEditorUndoFileNamesMatchTheQuitCleanup
INTEGRATION_8 = TestAsyncComposerFinalOnlyUndoAndGuardsVim|TestComposerCanEditPopulatedEnvironmentEndpoint|TestEditorCloseWorkspaceSaveFailureIsAtomic|TestEditorQueryEditsReuseHiddenHostView|TestEditorQuitWaitsForAPendingInsertKey|TestEditorResponseCommittedDuringACommandShowsAfterResync|TestEditorResponseViewAndTabRestoration|TestEnvironmentIntrospectionUsesResolvedEndpointAndHeaders|TestPreviousResponseLoadFailurePreservesAttemptOutcome|TestWorkflowNativeControlsAndLayoutsPreserveDocuments|TestEditorSingleQuitRunsTheFinalSaveAfterADeferredRequest
INTEGRATION_9 = TestAsyncFormattingResponsivenessAndStaleRevision|TestEditorBlurSavesWithoutFormatting|TestFormatSurvivesBlurWithLatePopup|TestCommittedResponseCanRetryDisplay|TestComposerStillRejectsDifferentOrInvalidEnvironmentEndpoint|TestEditorCountSurvivesBlurAndRefocus|TestEditorRenderedScrollRows|TestEditorResyncInstallsATabWhoseActivationWasUnanswered|TestEditorVimToggleAgreesAfterAnUnansweredRequest|TestEnvironmentEditorSharesNativeSemantics|TestEnvironmentResolverFollowsInputFocus|TestEnvironmentResolverPreviewFollowsClosingQuote|TestEditorVimToggleWaitsForALiteralReplaceKey
INTEGRATION_10 = TestEditorNotificationsSurviveAClosedChannel|TestAsyncComposerRollsBackPartialMutation|TestCallAfterAPasteOverASelectionSeesThePaste|TestEditorEvictionOfAnUnchangedRequestSyncsNothing|TestComposerKeepsSchemaWhenTemplateResolvesToLoadingEndpoint|TestEditorBatchIsDeferredBehindAPendingCommand|TestEditorCheckpointProbeObservesTheRealFlush|TestEditorCommentProtectsJSONAndResponses|TestEditorCommentSelectionRoundTrip|TestEditorManagedSelectionAutosavePreservesUndoRedo|TestEditorSharedHeadersBufferAndSend|TestResponseViewerColorsTokensLikeNeovimJSON|TestResponseViewerDrawsOneBufferInBothViews|TestQueryMirrorFollowsEditsWithoutTheFullText|TestShutdownCancelsAndDrainsRequestWorkers|TestEditorQuitWaitsForALiteralReplaceKey|TestEditorShutdownDoesNotWaitForAnEditorThatAnswersNothing
# Timed host-loop runs on real Neovim. They assert a drain limit in wall time, so
# they run alone, after the parallel shards have finished, and their limits are
# the ones in the tests.
# TestEditorSendNeverWaitsForFormatting bounds Send's wall time, so it runs here
# rather than beside the shards.
INTEGRATION_TAIL = TestComposerPaneResizeDrainLatency|TestComposerProgramPaneResizeDrainLatency|TestEditorProgramSwipeWithComposerDrainLatency|TestEditorUpdateDoesNotWaitForAStalledEditor|TestEditorSendNeverWaitsForFormatting
# Fast-tier tests whose point is the race detector: they only fail under -race,
# so make check (no race) cannot see them. Run as one more process beside the shards.
# One painter runs on the event loop; these run the terminal pipeline's other
# goroutines (size watcher, raw writes, panic restore) on a
# pseudo-terminal, the helper process race-instrumented too.
INTEGRATION_RACE = TestTerminalProgramOnAPseudoTerminal|TestTerminalProgramRestoresTheTerminalOnPanic|TestTerminalProgramPaintsOnceAfterAnInputBurst
INTEGRATION_BIN = .cache/integration.test
INTEGRATION_RACE_BIN = .cache/integration-race.test
INTEGRATION_JOBS = 12

# Each process stops after 3 minutes with a goroutine dump: a hang fails
# the gate instead of stalling it.
# Limit (2026-11-05): at most 25 s wall. Both test binaries, the race one
# included, are built first and side by side, so no compile competes with the
# shards for the CPU.
integration: integration-build
	$(MAKE) -j$(INTEGRATION_JOBS) integration-1 integration-2 integration-3 integration-4 integration-5 integration-6 integration-7 integration-8 integration-9 integration-10 integration-native integration-race
	$(MAKE) integration-tail

integration-build:
	$(MAKE) -j2 integration-build-tui integration-build-race

integration-build-tui:
	go test -c -o $(INTEGRATION_BIN) ./internal/tui

integration-build-race:
	go test -race -c -o $(INTEGRATION_RACE_BIN) ./internal/tui

integration-1 integration-2 integration-3 integration-4 integration-5 integration-6 integration-7 integration-8 integration-9 integration-10: integration-%:
	cd internal/tui && VELOQL_SHARE_NEOVIM=1 VELOQL_REQUIRE_EDITOR=1 ../../$(INTEGRATION_BIN) -test.timeout=3m -test.count=1 -test.run '^($(INTEGRATION_$*))$$'

integration-tail:
	cd internal/tui && VELOQL_SHARE_NEOVIM=1 VELOQL_REQUIRE_EDITOR=1 ../../$(INTEGRATION_BIN) -test.timeout=3m -test.count=1 -test.run '^($(INTEGRATION_TAIL))$$'

integration-race:
	cd internal/tui && ../../$(INTEGRATION_RACE_BIN) -test.timeout=3m -test.short -test.count=1 -test.run '^($(INTEGRATION_RACE))$$'

integration-native:
	cd internal/tui && VELOQL_E2E=1 ../../$(INTEGRATION_BIN) -test.timeout=3m -test.count=1 -test.run '^TestNativeEditorInOneLaunch$$'

# Nightly, or on render changes: measure the budget table (PTY at 100x30, 200
# tabs, 1 MiB response, 300 samples, median of 3) and fail only when a metric is
# worse than docs/perf-baseline.json allows (each metric carries its tolerance).
# Budget targets are printed for information. Run it alone: nothing else heavy
# may be running. Add ARGS=-baseline to rewrite docs/perf-baseline.json.
perf:
	go run ./cmd/veloql-perf $(ARGS)
	VELOQL_TIMING=1 go test ./internal/tui -run '^(TestResponseViewerOpensASixteenMiBResponse|TestTypingIsUnaffectedByAOneMiBQuery)$$' -count=1 -v

# Everything, including the tests that start a real Neovim.
test:
	go test ./...

build:
	go build ./...
	go build -o bin/veloql ./cmd/veloql

run:
	go run ./cmd/veloql

setup-editor:
	sh scripts/setup_editor.sh

# Release builds embed a trimmed, pinned Neovim per OS and architecture.
# The bundles and binaries are build outputs (.gitignore). The archives carry
# no macOS extended attributes, which GNU tar would warn about on Linux.
RELEASE_TARGETS = darwin/amd64 darwin/arm64 linux/amd64 linux/arm64
# The version veloql version reports; the release workflow passes the tag.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

release:
	go run ./scripts/nvim-bundle
	for t in $(RELEASE_TARGETS); do \
		name=veloql-$${t%/*}-$${t#*/}; rm -rf dist/$$name; mkdir -p dist/$$name || exit 1; \
		CGO_ENABLED=0 GOOS=$${t%/*} GOARCH=$${t#*/} go build -tags veloql_release -trimpath -ldflags "-X github.com/veloql/veloql/internal/cli.Version=$(VERSION)" -o dist/$$name/veloql ./cmd/veloql || exit 1; \
		cp LICENSE NOTICE THIRD_PARTY_NOTICES README.md dist/$$name/ || exit 1; \
		COPYFILE_DISABLE=1 tar --no-xattrs -czf dist/$$name.tar.gz -C dist $$name || exit 1; \
	done
	go run ./scripts/legal -source dist
	git diff --quiet -- THIRD_PARTY_NOTICES || { echo 'THIRD_PARTY_NOTICES is stale: commit what scripts/legal wrote' >&2; exit 1; }
	cd dist && shasum -a 256 *.tar.gz > checksums.txt

# The Homebrew formula for the archives in dist/ (veloql/homebrew-tap).
formula:
	sh scripts/homebrew-formula.sh "$(VERSION)" dist/checksums.txt > dist/veloql.rb

# The website's screenshot (site/screenshot.svg): the real program and a real
# Neovim against a recorded Countries API (internal/tui/testdata/screenshot).
screenshot:
	VELOQL_E2E=1 VELOQL_SCREENSHOT=$(CURDIR)/site/screenshot.svg go test -count=1 -run '^TestScreenshot$$' ./internal/tui

# THIRD_PARTY_NOTICES, regenerated after a dependency or Neovim change.
notices:
	go run ./scripts/legal

# The release binary for this machine, copied alone into an empty directory
# with an empty HOME, starts and sends a request (this machine, not a clean one).
check-release:
	go run ./scripts/nvim-bundle -only $$(go env GOOS)/$$(go env GOARCH)
	CGO_ENABLED=0 go build -tags veloql_release -trimpath -ldflags "-X github.com/veloql/veloql/internal/cli.Version=$(VERSION)" -o dist/veloql-$$(go env GOOS)-$$(go env GOARCH)/veloql ./cmd/veloql
	python3 scripts/check_release.py --binary dist/veloql-$$(go env GOOS)-$$(go env GOARCH)/veloql
