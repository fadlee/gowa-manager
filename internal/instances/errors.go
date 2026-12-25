package instances

import "errors"

var (
	ErrNotFound = errors.New("instance not found")
	ErrConflict = errors.New("instance conflict")
	// ErrInvalidConfig wraps every rejection by ValidateConfig.
	ErrInvalidConfig = errors.New("invalid config")
)
