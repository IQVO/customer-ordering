// Package decodeerr describes a decoding failure without quoting what was
// being decoded. The CloudEvents SDK and encoding/json put payload bytes and
// values into their error texts, which would otherwise reach logs, span status
// and dead-letter headers.
package decodeerr

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Describe returns an error naming the kind of failure and, where it is known
// from the Go target type, the field. It never wraps err.
func Describe(err error) error {
	var syntax *json.SyntaxError
	var mismatch *json.UnmarshalTypeError
	var badTime *time.ParseError
	switch {
	case errors.As(err, &syntax):
		return fmt.Errorf("invalid JSON at offset %d", syntax.Offset)
	case errors.As(err, &mismatch):
		return fmt.Errorf("field %q: wrong JSON type, want %s", mismatch.Field, mismatch.Type)
	case errors.As(err, &badTime):
		return errors.New("invalid timestamp")
	default:
		return errors.New("cannot be decoded")
	}
}
