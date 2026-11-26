package pkgerrors

var (
	ErrUnknown                 = &ErrorCommon{ErrorType: ErrorTypeUnknown}
	ErrNotImplemented          = &ErrorCommon{ErrorType: ErrorTypeNotImplemented}
	ErrValidation              = &ErrorCommon{ErrorType: ErrorTypeValidation}
	ErrNotFound                = &ErrorCommon{ErrorType: ErrorTypeNotFound}
	ErrNotCreated              = &ErrorCommon{ErrorType: ErrorTypeNotCreated}
	ErrNotUpdated              = &ErrorCommon{ErrorType: ErrorTypeNotUpdated}
	ErrConflict                = &ErrorCommon{ErrorType: ErrorTypeConflict}
	ErrNotFoundCached          = &ErrorCommon{ErrorType: ErrorTypeNotFoundCached}
	ErrNotCached               = &ErrorCommon{ErrorType: ErrorTypeNotCached}
	ErrNotCacheable            = &ErrorCommon{ErrorType: ErrorTypeNotCacheable}
	ErrNotCachedReadSet        = &ErrorCommon{ErrorType: ErrorTypeNotCachedReadSet}
	ErrNotCachedReadAlreadySet = &ErrorCommon{ErrorType: ErrorTypeNotCachedReadAlreadySet}
)
