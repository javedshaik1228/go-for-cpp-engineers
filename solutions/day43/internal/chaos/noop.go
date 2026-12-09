//go:build !chaos

// Package chaos holds fault injection hooks that only compile when the "chaos"
// build tag is passed. In default builds Enabled is false and every method
// compiles to a zero-cost no-op so fault injection can never ship by accident.
package chaos

import (
	"context"
	"net/http"
)

const Enabled = false

// Injector is a compiled-out stub in non-chaos builds.
type Injector struct{}

func New() *Injector { return nil }

func (*Injector) RegisterRoutes(*http.ServeMux) {}

func (*Injector) Inject(context.Context, string) error { return nil }
