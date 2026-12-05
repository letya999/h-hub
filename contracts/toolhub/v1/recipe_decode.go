package v1

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// UnmarshalJSON strictly decodes the structured recipe shape. Flat
// recipes predate the structured contract and never shipped in a
// release, so they are not read back: an unknown or missing key fails
// the decode instead of reviving a stored approval.
func (r *Recipe) UnmarshalJSON(raw []byte) error {
	type wire Recipe
	var parsed wire
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&parsed); err != nil {
		return fmt.Errorf("decode structured recipe: %w", err)
	}
	*r = Recipe(parsed)
	return nil
}
