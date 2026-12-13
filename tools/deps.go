//go:build tools

// Package tools pins dependencies that later phases import, so `go mod tidy`
// keeps them and parallel agents never have to edit go.mod at the same time.
package tools

import (
	_ "github.com/anthropics/anthropic-sdk-go"
	_ "github.com/robfig/cron/v3"
	_ "golang.org/x/oauth2/google"
	_ "google.golang.org/api/calendar/v3"
	_ "google.golang.org/api/option"
)
