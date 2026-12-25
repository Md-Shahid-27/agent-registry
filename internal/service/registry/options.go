// Package registry implements transport-independent application services for
// managing versioned agent configurations and system pins.
package registry

import "log/slog"

// Option configures optional dependencies of Service.
type Option func(*Service)

// WithLogger configures the structured logger used for unexpected storage or
// internal errors. A nil logger is ignored, leaving the default discard logger.
func WithLogger(logger *slog.Logger) Option {
	return func(s *Service) {
		if logger != nil {
			s.logger = logger
		}
	}
}
