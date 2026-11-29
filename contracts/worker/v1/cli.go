package v1

// CLICredential binds a broker lease to a single CLI call. It is delivered
// on Docker exec stdin, outside the worker launch specification.
type CLICredential struct {
	Call      string `json:"call"`
	ExpiresAt int64  `json:"expires_at"`
	Value     string `json:"value"`
}
