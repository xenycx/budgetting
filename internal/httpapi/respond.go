package httpapi

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

// ErrorBody is the single error envelope of the API (docs/CONVENTIONS.md):
//
//	{"error": {"code": "validation", "message": "…", "fields": {"amount_minor": "required"}}}
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// Stable error codes used across modules.
const (
	CodeValidation   = "validation"
	CodeUnauthorized = "unauthorized"
	CodeForbidden    = "forbidden"
	CodeNotFound     = "not_found"
	CodeConflict     = "conflict"
	CodeSetupNeeded  = "setup_required"
	CodeSetupDone    = "setup_complete"
	CodeCSRF         = "csrf"
	CodeUpstream     = "upstream"
	CodeInternal     = "internal"
)

// APIError lets services return typed errors that handlers map with Fail.
type APIError struct {
	Status int
	Detail ErrorDetail
}

func (e *APIError) Error() string { return e.Detail.Code + ": " + e.Detail.Message }

func NewError(status int, code, msg string) *APIError {
	return &APIError{Status: status, Detail: ErrorDetail{Code: code, Message: msg}}
}

func Validation(fields map[string]string) *APIError {
	return &APIError{Status: http.StatusUnprocessableEntity, Detail: ErrorDetail{Code: CodeValidation, Message: "invalid input", Fields: fields}}
}

var (
	ErrNotFound     = NewError(http.StatusNotFound, CodeNotFound, "not found")
	ErrUnauthorized = NewError(http.StatusUnauthorized, CodeUnauthorized, "sign in required")
	ErrForbidden    = NewError(http.StatusForbidden, CodeForbidden, "not allowed")
)

// Abort writes an error envelope and aborts the chain.
func Abort(c *gin.Context, status int, code, msg string) {
	c.AbortWithStatusJSON(status, ErrorBody{Error: ErrorDetail{Code: code, Message: msg}})
}

// Fail maps any error to the envelope. *APIError keeps its status; anything
// else becomes a 500 whose details are logged, never sent.
func Fail(c *gin.Context, err error) {
	var ae *APIError
	if errors.As(err, &ae) {
		c.AbortWithStatusJSON(ae.Status, ErrorBody{Error: ae.Detail})
		return
	}
	_ = c.Error(err)
	Abort(c, http.StatusInternalServerError, CodeInternal, "internal error")
}

// OK writes 200 with v as the JSON body (no wrapper object).
func OK(c *gin.Context, v any) { c.JSON(http.StatusOK, v) }

// Created writes 201 with v.
func Created(c *gin.Context, v any) { c.JSON(http.StatusCreated, v) }

// BindJSON decodes the body into dst; on failure it writes a 422 and returns false.
func BindJSON(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		Fail(c, Validation(map[string]string{"body": err.Error()}))
		return false
	}
	return true
}
