package pkgerrors

import "net/http"

type ErrorType string

const (
	ErrorTypeUnknown                 ErrorType = "ERR_UNKNOWN"
	ErrorTypeNotImplemented          ErrorType = "ERR_NOT_IMPLEMENTED"
	ErrorTypeValidation              ErrorType = "ERR_VALIDATION"
	ErrorTypeNotFound                ErrorType = "ERR_NOT_FOUND"
	ErrorTypeNotCreated              ErrorType = "ERR_NOT_CREATED"
	ErrorTypeNotUpdated              ErrorType = "ERR_NOT_UPDATED"
	ErrorTypeConflict                ErrorType = "ERR_CONFLICT"
	ErrorTypeNotFoundCached          ErrorType = "ERR_NOT_FOUND_CACHED"
	ErrorTypeNotCached               ErrorType = "ERR_NOT_CACHED"
	ErrorTypeNotCacheable            ErrorType = "ERR_NOT_CACHEABLE"
	ErrorTypeNotCachedReadSet        ErrorType = "ERR_NOT_CACHED_READ_SET"
	ErrorTypeNotCachedReadAlreadySet ErrorType = "ERR_NOT_CACHED_READ_ALREADY_SET"
)

func (e ErrorType) String() string {
	return string(e)
}

func (e ErrorType) StatusCode() int {
	switch e {
	default:
		return http.StatusInternalServerError
	case ErrorTypeNotFound, ErrorTypeNotCached:
		return http.StatusNotFound
	}
}
