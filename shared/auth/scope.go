package auth

// Scope is the subset of verified claims required for a decision.
type Scope struct {
	Purpose string
	Subject string
	Owner   string
	Space   string
	Target  string
}

// CanAct requires the verified scope to match the expected scope exactly.
func CanAct(claims, expected Scope) bool {
	return expected != (Scope{}) && claims == expected
}
