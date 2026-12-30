package middleware

import (
	"context"

	"github.com/reekoheek/aim/pkg/strategy"
)

type Factory func() Middleware

type Middleware interface {
	Prepare() ([]string, error)
	Started(url string, exited <-chan struct{})
	Stopping(ctx context.Context)
	Wrap(path string, next strategy.Strategy) strategy.Strategy
}
