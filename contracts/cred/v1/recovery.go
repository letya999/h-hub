package v1

// RecoveryPin is a catalog observation for a live connector slot.
type RecoveryPin struct {
	Connector, Request, Owner, Space, Recipe, Digest, CatalogDigest string
}
