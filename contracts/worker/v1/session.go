package v1

import (
	"encoding/json"
	"io"

	herrors "github.com/letya999/h-hub/shared/errors"
)

// WriteReq feeds input into a live session. Keys names a control key
// (ctrl-c, ctrl-d, enter, esc, tab) instead of raw bytes.
type WriteReq struct {
	Session string `json:"session"`
	Data    string `json:"data,omitempty"`
	Key     string `json:"key,omitempty"`
	YieldMS int    `json:"yield_ms,omitempty"`
	Since   uint64 `json:"since,omitempty"`
}

type ReadReq struct {
	Session  string `json:"session"`
	Since    uint64 `json:"since"`
	MaxBytes int    `json:"max_bytes,omitempty"`
	Spill    bool   `json:"spill,omitempty"`
	Offset   uint64 `json:"offset,omitempty"`
}

type CloseReq struct {
	Session string `json:"session"`
	Signal  string `json:"signal,omitempty"` // int, term, kill; default term
}

type SessionView struct {
	ID        string `json:"id"`
	Running   bool   `json:"running"`
	Active    bool   `json:"active"`
	ExitCode  int    `json:"exit_code"`
	Pty       bool   `json:"pty"`
	Cursor    uint64 `json:"cursor"`
	Dropped   uint64 `json:"dropped_bytes"`
	StartedAt int64  `json:"started_at"`
	Command   string `json:"command"`
}

type SessionResp struct {
	Status   string `json:"status"` // running or exited
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
	Cursor   uint64 `json:"cursor"`
	Dropped  uint64 `json:"dropped_bytes"`
	Missed   bool   `json:"missed,omitempty"`
}

type ListResp struct {
	Sessions []SessionView `json:"sessions"`
}

func validSession(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func validKey(key string) (byte, bool) {
	switch key {
	case "ctrl-c":
		return 3, true
	case "ctrl-d":
		return 4, true
	case "enter":
		return '\r', true
	case "esc":
		return 27, true
	case "tab":
		return '\t', true
	}
	return 0, false
}

func decodeInto(in io.Reader, dst any) error {
	dec := json.NewDecoder(in)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return herrors.Wrap(herrors.CodeInvalid, "err.decode", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return herrors.New(herrors.CodeInvalid, "err.decode")
	}
	return nil
}

func DecodeWrite(in io.Reader) (WriteReq, error) {
	var r WriteReq
	if err := decodeInto(in, &r); err != nil {
		return r, err
	}
	if !validSession(r.Session) || r.YieldMS < 0 || r.YieldMS > int(MaxYield.Milliseconds()) {
		return r, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("slot", "session") //nolint:wrapcheck // shared error form
	}
	if r.Key != "" {
		if _, ok := validKey(r.Key); !ok {
			return r, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("slot", "key") //nolint:wrapcheck // shared error form
		}
	}
	if len(r.Data) > 32<<10 || r.Data != "" && r.Key != "" {
		return r, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("slot", "data") //nolint:wrapcheck // shared error form
	}
	return r, nil
}

func KeyByte(key string) byte {
	b, _ := validKey(key)
	return b
}

func DecodeRead(in io.Reader) (ReadReq, error) {
	var r ReadReq
	if err := decodeInto(in, &r); err != nil {
		return r, err
	}
	if !validSession(r.Session) || r.MaxBytes < 0 || r.MaxBytes > 256<<10 {
		return r, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("slot", "session") //nolint:wrapcheck // shared error form
	}
	return r, nil
}

func DecodeClose(in io.Reader) (CloseReq, error) {
	var r CloseReq
	if err := decodeInto(in, &r); err != nil {
		return r, err
	}
	if !validSession(r.Session) {
		return r, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("slot", "session") //nolint:wrapcheck // shared error form
	}
	switch r.Signal {
	case "", "int", "term", "kill":
	default:
		return r, herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("slot", "signal") //nolint:wrapcheck // shared error form
	}
	return r, nil
}
