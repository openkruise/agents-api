package e2b

import "errors"

// Error types mirroring the official E2B SDK's error hierarchy. Each carries
// the message the official SDK composes for the same condition so callers
// porting from JS can match on the same names.

// AuthenticationError is returned for HTTP 401 responses.
type AuthenticationError struct {
	Message string
}

func (e *AuthenticationError) Error() string { return e.Message }

// RateLimitError is returned for HTTP 429 responses.
type RateLimitError struct {
	Message string
}

func (e *RateLimitError) Error() string { return e.Message }

// ServiceBusyError is returned for HTTP 503 responses.
type ServiceBusyError struct {
	Message string
}

func (e *ServiceBusyError) Error() string { return e.Message }

// VolumeError is the base error for all volume errors.
type VolumeError struct {
	// StatusCode is the HTTP status of the response that produced this error, when there was one.
	StatusCode int
	Message    string
}

func (e *VolumeError) Error() string { return e.Message }

// VolumeNotFoundError is returned when a volume does not exist (HTTP 404 on
// an ID-addressed volume route).
type VolumeNotFoundError struct {
	VolumeError
}

// VolumePathNotFoundError is returned when a file or directory does not exist
// inside a volume (HTTP 404 on a volume content route).
type VolumePathNotFoundError struct {
	VolumeError
}

// AsVolumeError reports whether err is any of the volume error types, i.e.
// VolumeError, VolumeNotFoundError or VolumePathNotFoundError — the official
// VolumeError class hierarchy, which Go's errors.As cannot walk across
// embedding.
func AsVolumeError(err error) (*VolumeError, bool) {
	var volumeErr *VolumeError
	if errors.As(err, &volumeErr) {
		return volumeErr, true
	}
	var notFound *VolumeNotFoundError
	if errors.As(err, &notFound) {
		return &notFound.VolumeError, true
	}
	var pathNotFound *VolumePathNotFoundError
	if errors.As(err, &pathNotFound) {
		return &pathNotFound.VolumeError, true
	}
	return nil, false
}
