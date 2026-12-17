// Package output prints readings for the command line.
package output

import (
	"encoding/json"
	"io"
)

// RenderJSON writes a value as JSON, on one line unless it is pretty.
func RenderJSON(w io.Writer, v any, isPretty bool) error {
	enc := json.NewEncoder(w)
	if isPretty {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}
