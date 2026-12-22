package responses

// ErrorResponseDTO follows the same StatusCode / Result / StatusMessage shape
// as the other response DTOs, with two additions for troubleshooting:
//   - ErrorCode:  a stable machine-readable code, e.g. "not_found"
//   - RequestId:  the request ID, so a user or support can quote it and the
//     matching log lines can be found
//
// Result is always null for errors.
type ErrorResponseDTO struct {
	StatusCode    int
	Result        any
	StatusMessage string
	ErrorCode     string
	RequestId     string
}

// NewErrorResponse builds the standard error body.
func NewErrorResponse(status int, code, message, requestID string) *ErrorResponseDTO {
	return &ErrorResponseDTO{
		StatusCode:    status,
		Result:        nil,
		StatusMessage: message,
		ErrorCode:     code,
		RequestId:     requestID,
	}
}
