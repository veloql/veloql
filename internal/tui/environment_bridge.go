package tui

import "github.com/veloql/veloql/internal/environment"

// Parsing environments and resolving {{name}} references belong to package
// environment, which the CLI shares.
const (
	initialEnvironments   = environment.Initial
	timeoutKey            = environment.TimeoutKey
	defaultRequestTimeout = environment.DefaultTimeout
)

var (
	environmentReference    = environment.Reference
	cleanJSONC              = environment.CleanJSONC
	parseEnvironments       = environment.Parse
	requestTimeout          = environment.RequestTimeout
	lookupEnvironment       = environment.Lookup
	resolveEnvironmentText  = environment.ResolveText
	resolveEnvironmentValue = environment.ResolveValue
	resolveEnvironmentJSON  = environment.ResolveJSON
	environmentNames        = environment.Names
	resolveRequestInputs    = environment.ResolveRequestInputs
)
