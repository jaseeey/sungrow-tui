package output

import (
	"encoding/json"
	"io"
)

func RenderJSON(w io.Writer, v any, pretty bool) error {
	if pretty {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	enc := json.NewEncoder(w)
	return enc.Encode(v)
}
