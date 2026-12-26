package kafka

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// decodeFault describes why a message could not be decoded WITHOUT quoting it:
// the CloudEvents SDK and encoding/json put payload bytes and values into their
// error text, which would reach logs, spans and the x-dlq-error header.
func decodeFault(err error) string {
	var syntax *json.SyntaxError
	var mismatch *json.UnmarshalTypeError
	var badTime *time.ParseError
	switch {
	case errors.As(err, &syntax):
		return fmt.Sprintf("invalid JSON at offset %d", syntax.Offset)
	case errors.As(err, &mismatch):
		return fmt.Sprintf("field %q has the wrong JSON type", mismatch.Field)
	case errors.As(err, &badTime):
		return "a time value is not RFC 3339"
	default:
		return "the message cannot be decoded"
	}
}
