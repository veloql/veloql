package tui

import "github.com/veloql/veloql/internal/client"

// HTTP execution and request-input validation belong to package client.
type headerValidationError = client.HeaderError

var (
	defaultRequestHeaders   = client.DefaultHeaders
	decodeUniqueJSON        = client.DecodeUniqueJSON
	parseEditorVariables    = client.ParseVariables
	parseEditorHeaders      = client.ParseHeaders
	validRequestHeaderName  = client.ValidHeaderName
	validRequestHeaderValue = client.ValidHeaderValue
	performEditorRequest    = client.Perform
)
