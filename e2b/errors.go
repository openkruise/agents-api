package e2b

import "errors"

// Error types mirroring the error hierarchy of the official E2B SDK, with the
// baseline being the official Python SDK `e2b` 2.68.0. Each carries the
// message the official SDK composes for the same condition.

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

// AsVolumeError reports whether err is any of the volume error types, i.e.
// VolumeError or VolumeNotFoundError — the official VolumeError class
// hierarchy, which Go's errors.As cannot walk across embedding.
func AsVolumeError(err error) (*VolumeError, bool) {
	var volumeErr *VolumeError
	if errors.As(err, &volumeErr) {
		return volumeErr, true
	}
	var notFound *VolumeNotFoundError
	if errors.As(err, &notFound) {
		return &notFound.VolumeError, true
	}
	return nil, false
}
