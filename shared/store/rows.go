package store

import (
	"database/sql"
	"fmt"
)

// RowScanner is shared by a single SQL row and the active row of a cursor.
type RowScanner interface {
	Scan(...any) error
}

// CollectRows consumes and closes rows, preserving the initial slice shape
// when the result is empty.
func CollectRows[T any](rows *sql.Rows, out []T, scan func(RowScanner) (T, error)) ([]T, error) {
	defer rows.Close() //nolint:errcheck // Rows.Err reports cursor errors
	for rows.Next() {
		row, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("scan row: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read rows: %w", err)
	}
	return out, nil
}
