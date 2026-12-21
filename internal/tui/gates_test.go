package tui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// neovimTestGates says where each real-Neovim test that is not on an
// INTEGRATION_n list is covered: by a counterpart test in make check, make e2e
// or make integration, by its own make e2e step, or "on request" with the
// reason it runs only when asked.
var neovimTestGates = map[string]string{
	"TestAsyncFormattingCapturesRevisionAfterSourceSave":        "`TestJourney08FormatCommandAndSaveOnBlur` in make e2e",
	"TestAsyncFormattingFailureVisibleWithUnacceptedCompletion": "`TestJourney08FormatCommandAndSaveOnBlur` in make e2e (invalid text unchanged)",
	"TestDesktopSelectAllThenPasteIsOrdered":                    "`TestJourneyPasteOverSelectAllKeepsInsert` in make e2e",
	"TestEditorAutosavesWhileTyping":                            "`TestNativeEditorInOneLaunch` in make integration",
	"TestEditorBracketLiteralAndPaste":                          "`TestNativeEditorInOneLaunch` (pairing) in make integration and journey 9 (pasted braces arrive verbatim) in make e2e",
	"TestEditorBracketMappings":                                 "`TestNativeEditorInOneLaunch` in make integration",
	"TestEditorCompletionDoesNotFlashStatusMessages":            "`TestJourney06TypeAndAcceptCompletion` in make e2e",
	"TestEditorDividerDragDrainLatency":                         "`TestHostDrainsDividerDrag` in make e2e (host event loop on the fake)",
	"TestEditorDividerGeometryDoesNotReinitializeOrSave":        "`TestFakeDividerGeometryDoesNotReinitializeOrSave` in make check",
	"TestEditorDividerRenderingMatchesFreshLayout":              "`TestFakeDividerRenderingMatchesFreshLayout` in make check and `TestFakeDividerRenderingMatchesFreshLayoutWithComposer`",
	"TestEditorDividerResizeNeverBlank":                         "`TestFakeDividerResizeNeverBlank` in make check",
	"TestEditorDividerResizeSettledFrame":                       "`TestFakeDividerResizeSettledFrame` in make check",
	"TestEditorDragStaysInOriginPane":                           "`TestFakeDragStaysInOriginPane` in make check",
	"TestEditorFilesAndViewsSurviveRestart":                     "`TestJourney22RestartAndRestore` in make e2e",
	"TestEditorFocusDoesNotResetViewport":                       "`TestJourney23WheelAcrossPanes` in make e2e",
	"TestEditorFooterClickPreservesCursor":                      "`TestFakeFooterClickSendsNoMouseInput` in make check",
	"TestEditorFooterStaysInsideShrinkingPane":                  "`TestNativeEditorInOneLaunch` in make integration (ruler after a shrink)",
	"TestEditorGeometryLeavesRootGridStable":                    "`TestFakeGeometryLeavesRootGridStable` in make check",
	"TestEditorLongLinesScrollWithoutWrapping":                  "`TestNativeEditorInOneLaunch` in make integration",
	"TestEditorLongSwipeDrainLatency":                           "`TestHostDrainsWheelSwipe` in make e2e (host event loop on the fake)",
	"TestEditorProgramDividerDragDrainLatency":                  "`TestHostDrainsDividerDrag` in make e2e (host event loop on the fake)",
	"TestEditorProgramSwipeDrainLatency":                        "`TestHostDrainsWheelSwipe` in make e2e (host event loop on the fake)",
	"TestEditorResizePreservesSelection":                        "`TestNativeEditorInOneLaunch` in make integration",
	"TestEditorResourceChurn":                                   "`make e2e` (own serial step `E2E_SERIAL`: 12 cycles on a real language service with one release checkpoint)",
	"TestEditorVerticalDividerKeepsBothEditorsAtLimits":         "`TestFakeVerticalDividerKeepsBothEditorsAtLimits` in make check",
	"TestEditorVimExitKeysStayEmbedded":                         "`TestNativeEditorInOneLaunch` in make integration",
	"TestEditorVimQuitCannotClosePane":                          "`TestNativeEditorInOneLaunch` in make integration",
	"TestEditorWheelBurstsAndBounds":                            "`TestFakeWheelBurstsKeepEveryEventInOrder` in make check",
	"TestEditorWheelDoesNotDependOnRedrawGrid":                  "`TestFakeWheelDoesNotDependOnRedrawGrid` in make check",
	"TestEditorWheelEventTargets":                               "`TestFakeWheelBurstsKeepEveryEventInOrder` in make check",
	"TestEditorWheelOneRow":                                     "`TestFakeWheelMovesOneRowPerEvent` in make check",
	"TestEditorWheelPreservesFocusAndSelection":                 "`TestFakeWheelPreservesFocusAndInput` in make check",
	"TestEditorWheelRapidReversal":                              "`TestFakeEditorWheelRapidReversal` in make check",
	"TestEditorWheelSynchronous":                                "`TestFakeWheelMovesOneRowPerEvent` in make check",
	"TestEnvironmentCompletionShowsTypeAndAcceptsReference":     "`TestJourney19PickAndEditEnvironment` in make e2e (item 5)",
	"TestEnvironmentJSONCSyntaxAcceptsTrailingCommas":           "`TestJourney19PickAndEditEnvironment` in make e2e (item 5)",
	"TestEnvironmentModalKeepsEditorInsideFrame":                "`TestFakeEnvironmentModalKeepsEditorInsideFrame` in make check",
	"TestEnvironmentModalPreservesBackdropAndPaintsCells":       "`TestFakeEnvironmentModalPreservesBackdropAndPaintsCells` in make check",
	"TestEnvironmentSendUsesLiveTypedValuesAndPreview":          "`TestJourney10HeaderWithEnvironmentReference` in make e2e (item 5)",
	"TestModalWheelCaptureAcrossBackgroundRegions":              "`TestFakeModalWheelCaptureAcrossBackgroundRegions` in make check",
	"TestNativeModalKeepsWideCharacters":                        "`TestFakeNativeModalKeepsWideCharacters` in make check",
	"TestRecordSessionCorpus":                                   "on request (a corpus recorder that skips without `VELOQL_RECORD_REDRAW=1`; the recorded corpus (`testdata/redraw/session.json`) is replayed and asserted by the tests in `redraw_corpus_test.go` in make check)",
	"TestTypingIsUnaffectedByAOneMiBQuery":                      "on request (a timing gate that skips without `VELOQL_TIMING=1`; `make perf` runs it and fails over its budget)",
	"TestResponseViewerOpensASixteenMiBResponse":                "on request (a timing gate that skips without `VELOQL_TIMING=1`; `make perf` runs it and fails over its budgets)",
	"TestResponseKeyboardNavigationInBothModes":                 "`TestFakeResponseKeysReachTheEditor` in make check",
	"TestSendAnswersToCtrlJAndF5":                               "`TestFakeSendAnswersToCtrlJAndF5` in make check",
	"TestShutdownSavesSessionOnce":                              "`TestFakeShutdownSavesSessionOnce` in make check",
	"TestWheelOwnershipAcrossAllNativeViews":                    "`TestFakeWheelOwnershipAcrossAllNativeViews` in make check",
	"TestWheelOwnershipOnSeparatorsAndCollapsedPanes":           "`TestFakeWheelOwnershipOnSeparatorsAndCollapsedPanes` in make check",
}

// Every test that starts a real Neovim (it skips under -short) has a gate: it
// is on a list that `make integration` runs, it has a counterpart that runs in
// `make check` or `make e2e`, or neovimTestGates says why it runs only on
// request. This test reads the Makefile lists and the test sources, so a new
// real-Neovim test without a gate fails make check.
func TestEveryNeovimTestHasAGate(t *testing.T) {
	t.Parallel()
	makefile, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, match := range regexp.MustCompile(`(?m)^INTEGRATION_(?:\d+|TAIL) = (.+)$`).FindAllStringSubmatch(string(makefile), -1) {
		for _, name := range strings.Split(match[1], "|") {
			if listed[name] {
				t.Errorf("%s is on the integration list twice", name)
			}
			listed[name] = true
		}
	}
	if len(listed) == 0 {
		t.Fatal("no INTEGRATION_n list in the Makefile")
	}

	// The race list names fast-tier tests; each must exist.
	raceList := regexp.MustCompile(`(?m)^INTEGRATION_RACE = (.+)$`).FindStringSubmatch(string(makefile))
	if raceList == nil {
		t.Fatal("no INTEGRATION_RACE list in the Makefile")
	}

	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(info os.FileInfo) bool { return strings.HasSuffix(info.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]map[string]bool{} // function -> package functions it names
	var tests []string
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv != nil || fn.Body == nil {
					continue
				}
				names := map[string]bool{}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if id, ok := n.(*ast.Ident); ok {
						names[id.Name] = true
					}
					return true
				})
				calls[fn.Name.Name] = names
				if strings.HasPrefix(fn.Name.Name, "Test") {
					tests = append(tests, fn.Name.Name)
				}
			}
		}
	}
	// hostFixture picks the fake under -short, so a test that uses it runs in
	// make check; it is not the real-Neovim path.
	barrier := map[string]bool{"hostFixture": true}
	var needsNeovim func(name string, seen map[string]bool) bool
	needsNeovim = func(name string, seen map[string]bool) bool {
		if name == "editorUsabilityFixture" || name == "requireRealEditor" {
			return true
		}
		if seen[name] || barrier[name] {
			return false
		}
		seen[name] = true
		for callee := range calls[name] {
			if _, isFunc := calls[callee]; isFunc && needsNeovim(callee, seen) {
				return true
			}
		}
		return false
	}

	gates := neovimTestGates
	exists := map[string]bool{}
	for _, name := range tests {
		exists[name] = true
	}

	// A reason row may point at the tests that cover the behavior elsewhere; each
	// name it gives must be a test (a prefix of one is not).
	for name, gate := range gates {
		if !strings.HasPrefix(gate, "on request") {
			continue
		}
		for _, ref := range regexp.MustCompile("`(Test\\w+)`").FindAllStringSubmatch(gate, -1) {
			if !exists[ref[1]] {
				t.Errorf("the reason for %s names %s, which is not a test", name, ref[1])
			}
		}
	}

	e2eSerial := regexp.MustCompile(`(?m)^E2E_SERIAL = (.+)$`).FindStringSubmatch(string(makefile))
	serial := map[string]bool{}
	if e2eSerial != nil {
		for _, name := range strings.Split(e2eSerial[1], "|") {
			serial[name] = true
			if !exists[name] {
				t.Errorf("E2E_SERIAL names %s, which is not a test", name)
			} else if !strings.HasPrefix(gates[name], "`make e2e`") {
				t.Errorf("%s is on E2E_SERIAL but neovimTestGates says %q", name, gates[name])
			}
		}
	}

	sort.Strings(tests)
	for _, name := range tests {
		// make e2e and make integration run these on the shared Neovim through
		// the journey harness, which has its own gate.
		if strings.HasPrefix(name, "TestJourney") || name == "TestNativeEditorInOneLaunch" || !needsNeovim(name, map[string]bool{}) {
			continue
		}
		gate, ok := gates[name]
		switch {
		case serial[name]:
			// Checked above: it is on the serial e2e step and the log says so.
		case listed[name]:
			if ok {
				t.Errorf("%s is on an INTEGRATION_n list and also in neovimTestGates (%q)", name, gate)
			}
		case !ok:
			t.Errorf("%s starts a real Neovim and has no gate: add it to INTEGRATION_n in the Makefile, or give it a counterpart or a reason in neovimTestGates", name)
		case strings.HasPrefix(gate, "on request"):
			if reason, ok := onRequestReason(gate); !ok {
				t.Errorf("%s runs on request without a usable reason (%q): %s", name, reason, gate)
			}
		case strings.HasPrefix(gate, "`make e2e`"):
			t.Errorf("%s says make e2e in neovimTestGates but is not on E2E_SERIAL", name)
		default:
			counterparts := regexp.MustCompile("`(Test\\w+)`").FindAllStringSubmatch(gate, -1)
			if len(counterparts) == 0 || !(strings.Contains(gate, "make check") || strings.Contains(gate, "make e2e") || strings.Contains(gate, "make integration")) {
				t.Errorf("%s has no required gate: %q", name, gate)
			}
			for _, c := range counterparts {
				if !exists[c[1]] {
					t.Errorf("%s names the counterpart %s, which does not exist", name, c[1])
				}
			}
		}
	}
	for _, name := range strings.Split(raceList[1], "|") {
		if !exists[name] {
			t.Errorf("the race list names %s, which is not a test", name)
		}
	}
	for name := range freshNeovimTests {
		if !exists[name] {
			t.Errorf("freshNeovimTests names %s, which is not a test", name)
		}
	}
	for name := range listed {
		if !exists[name] {
			t.Errorf("the integration list names %s, which is not a test", name)
		} else if !needsNeovim(name, map[string]bool{}) {
			t.Errorf("%s is on the integration list but does not start a real Neovim", name)
		}
	}
	for name := range gates {
		if !exists[name] {
			t.Errorf("neovimTestGates names %s, which is not a test", name)
		} else if !serial[name] && !needsNeovim(name, map[string]bool{}) {
			t.Errorf("neovimTestGates names %s, which does not start a real Neovim", name)
		}
	}
}

// onRequestReason reads the parenthesised reason of an "on request" gate: why
// the test runs only when asked. A reason must be stated in a few words.
func onRequestReason(gate string) (string, bool) {
	rest, ok := strings.CutPrefix(gate, "on request (")
	if !ok {
		return "", false
	}
	reason := rest
	if end := strings.Index(reason, ")."); end >= 0 {
		reason = reason[:end]
	} else {
		reason = strings.TrimSuffix(reason, ")")
	}
	reason = strings.TrimSpace(reason)
	return reason, len(strings.Fields(reason)) >= 5
}

func TestOnRequestReasonIsUsable(t *testing.T) {
	t.Parallel()
	for gate, want := range map[string]bool{
		"on request":       false,
		"on request ()":    false,
		"on request (  )":  false,
		"on request (n/a)": false,
		"on request (a corpus recorder that skips without an environment variable)": true,
	} {
		if _, ok := onRequestReason(gate); ok != want {
			t.Errorf("%q: usable = %t, want %t", gate, ok, want)
		}
	}
}

// A test that compares wall time against a limit cannot give a trustworthy
// verdict in make check, where it shares the machine with the whole short
// suite. Every such test in this package (not only TestHost*) skips itself
// under -short with skipTimedUnderShort and runs in make e2e (E2E_TIMED,
// serially, alone), or is named in untimedByDesign with the reason its limit is
// not a performance verdict. A limit comparison is a <, <=, > or >= with a
// time.Since or Sub call, or a variable assigned from one, on either side. The
// scan follows calls to helpers in this package.
var untimedByDesign = map[string]string{
	"TestJumpAcrossTwoThousandTabsUnderOneMillisecond": "the limit is 1 ms per jump against about 10 us measured, a hundred times of slack: only an algorithmic regression (757 ms before the geometry was hoisted) can trip it, and make check is the one fast gate for that regression",
}

func wallTimeLimitTests(t *testing.T) (timed map[string]bool, skips map[string]bool) {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(info os.FileInfo) bool { return strings.HasSuffix(info.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	type facts struct {
		limit, skip, gated bool
		calls              map[string]bool
	}
	all := map[string]*facts{}
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv != nil || fn.Body == nil {
					continue
				}
				f := &facts{calls: map[string]bool{}}
				fromClock := map[string]bool{} // variables assigned from time.Since or Sub
				isClock := func(e ast.Expr) bool {
					clock := false
					ast.Inspect(e, func(n ast.Node) bool {
						switch n := n.(type) {
						case *ast.CallExpr:
							if sel, ok := n.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Since" || sel.Sel.Name == "Sub") {
								clock = true
							}
						case *ast.Ident:
							if fromClock[n.Name] {
								clock = true
							}
						}
						return true
					})
					return clock
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.BasicLit:
						// Tests that run only under an environment variable.
						if strings.HasPrefix(n.Value, `"VELOQL_`) {
							f.gated = true
						}
					case *ast.SelectorExpr:
						if n.Sel.Name == "Short" {
							f.gated = true // testing.Short()
						}
					case *ast.AssignStmt:
						for i, rhs := range n.Rhs {
							if i < len(n.Lhs) && isClock(rhs) {
								if id, ok := n.Lhs[i].(*ast.Ident); ok {
									fromClock[id.Name] = true
								}
							}
						}
					case *ast.BinaryExpr:
						switch n.Op {
						case token.LSS, token.LEQ, token.GTR, token.GEQ:
							if isClock(n.X) || isClock(n.Y) {
								f.limit = true
							}
						}
					case *ast.CallExpr:
						if id, ok := n.Fun.(*ast.Ident); ok {
							f.calls[id.Name] = true
							if id.Name == "skipTimedUnderShort" {
								f.skip = true
							}
						}
					}
					return true
				})
				all[fn.Name.Name] = f
			}
		}
	}
	// What takes a test out of make check: it needs a real Neovim (skips under
	// -short), is a journey, or is gated by an environment variable.
	outOfCheck := map[string]bool{"requireRealEditor": true, "editorUsabilityFixture": true, "e2eEnabled": true, "guardNeovim": true, "startJourney": true}
	var reaches func(name string, seen map[string]bool) bool
	reaches = func(name string, seen map[string]bool) bool {
		f := all[name]
		if f == nil || seen[name] {
			return false
		}
		seen[name] = true
		if f.limit {
			return true
		}
		for callee := range f.calls {
			if reaches(callee, seen) {
				return true
			}
		}
		return false
	}
	var gatedOut func(name string, seen map[string]bool) bool
	gatedOut = func(name string, seen map[string]bool) bool {
		f := all[name]
		if f == nil || seen[name] {
			return false
		}
		seen[name] = true
		if f.gated || outOfCheck[name] {
			return true
		}
		for callee := range f.calls {
			// hostFixture chooses the fake under -short, so it does not take a
			// test out of make check.
			if callee == "hostFixture" {
				continue
			}
			if outOfCheck[callee] || gatedOut(callee, seen) {
				return true
			}
		}
		return false
	}
	timed, skips = map[string]bool{}, map[string]bool{}
	for name, f := range all {
		if !strings.HasPrefix(name, "Test") || name == "TestMain" {
			continue
		}
		if reaches(name, map[string]bool{}) && (f.skip || !gatedOut(name, map[string]bool{})) {
			timed[name] = true
		}
		if f.skip {
			skips[name] = true
		}
	}
	return timed, skips
}

func TestWallTimeLimitsRunInE2ENotInCheck(t *testing.T) {
	t.Parallel()
	makefile, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(?m)^E2E_TIMED = (.+)$`).FindStringSubmatch(string(makefile))
	if match == nil {
		t.Fatal("no E2E_TIMED list in the Makefile")
	}
	listed := map[string]bool{}
	for _, name := range strings.Split(match[1], "|") {
		listed[name] = true
	}
	timed, skips := wallTimeLimitTests(t)
	for name := range timed {
		if reason, ok := untimedByDesign[name]; ok {
			if len(strings.Fields(reason)) < 5 {
				t.Errorf("%s is untimed by design without a usable reason (%q)", name, reason)
			}
			continue
		}
		if strings.HasPrefix(name, "TestJourney") || name == "TestNativeEditorInOneLaunch" {
			continue // run only under VELOQL_E2E, in their own gate
		}
		if !skips[name] {
			t.Errorf("%s compares wall time against a limit but runs in make check: call skipTimedUnderShort and put it on E2E_TIMED, or name it in untimedByDesign with the reason", name)
		}
		if !listed[name] {
			t.Errorf("%s compares wall time against a limit but is not on E2E_TIMED in the Makefile", name)
		}
	}
	for name := range skips {
		if !listed[name] {
			t.Errorf("%s skips under -short but is not on E2E_TIMED", name)
		}
	}
	for name := range listed {
		if !timed[name] || !skips[name] {
			t.Errorf("E2E_TIMED names %s, which is not a timed test that skips under -short", name)
		}
	}
	for name := range untimedByDesign {
		if !timed[name] {
			t.Errorf("untimedByDesign names %s, which compares no wall time", name)
		}
	}
}
