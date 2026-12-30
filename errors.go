package gotify

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Sentinel errors. Match them with errors.Is against an error from any call.
var (
	// ErrUnauthorized: 401, a missing, wrong or expired token or password.
	ErrUnauthorized = errors.New("gotify: unauthorized")
	// ErrForbidden: 403, the credential is valid but not allowed to do this.
	ErrForbidden = errors.New("gotify: forbidden")
	// ErrElevationRequired: 403 because the client token isn't elevated
	// (Gotify 3+). Use Basic auth for the call, or ElevateClient first. An error
	// that matches it also matches ErrForbidden.
	ErrElevationRequired = errors.New("gotify: elevation required")
	// ErrNotFound: 404.
	ErrNotFound = errors.New("gotify: not found")
)

// ErrorBody is the JSON error body Gotify sends.
type ErrorBody struct {
	Error            string `json:"error"`
	ErrorCode        int    `json:"errorCode"`
	ErrorDescription string `json:"errorDescription"`
}

// Error is a non-2xx answer from Gotify.
type Error struct {
	// Status is the HTTP status.
	Status int
	Method string
	// Path is relative to the base URL, without the query.
	Path string
	// Body is the parsed error body, nil when the server sent something else
	// (a proxy's HTML page, for example).
	Body *ErrorBody
	// Description is Body.ErrorDescription, or the start of a non-JSON body.
	Description string
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("gotify: %s %s: %d", e.Method, e.Path, e.Status)
	if e.Description != "" {
		msg += " " + e.Description
	}
	return msg
}

// Is reports whether the error matches one of the sentinel errors.
func (e *Error) Is(target error) bool {
	switch target {
	case ErrUnauthorized:
		return e.Status == 401
	case ErrForbidden:
		return e.Status == 403
	case ErrElevationRequired:
		return e.Status == 403 && e.Body != nil && strings.Contains(strings.ToLower(e.Body.ErrorDescription), "not elevated")
	case ErrNotFound:
		return e.Status == 404
	}
	return false
}

func newError(status int, method, path string, body []byte) *Error {
	e := &Error{Status: status, Method: method, Path: path}
	var eb ErrorBody
	if json.Unmarshal(body, &eb) == nil && eb.Error != "" {
		e.Body = &eb
		e.Description = eb.ErrorDescription
		if e.Description == "" {
			e.Description = eb.Error
		}
	} else {
		d := strings.TrimSpace(string(body))
		if len(d) > 200 {
			d = d[:200]
		}
		e.Description = strings.ToValidUTF8(d, "")
	}
	return e
}
