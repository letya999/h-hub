package v1

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// ProxyLease is the signed egress capability a connector worker receives in
// its proxy variables. tool-hub signs it with the installation service key at
// launch; egress-gateway verifies it with the tool-hub public key. The lease
// is self-contained so the proxy keeps no state.
type ProxyLease struct {
	Recipe     string   `json:"recipe"`
	Hosts      []string `json:"hosts"`
	Expires    int64    `json:"expires"`
	PublicOnly bool     `json:"public_only,omitempty"`
}

const proxyLeasePurpose = "connector-egress"
const maxProxyLeaseHosts = 64

// MintProxyLease signs the lease reviewed at launch. The host list is copied
// from the approved recipe, never negotiated with the worker.
func MintProxyLease(priv ed25519.PrivateKey, lease ProxyLease) (string, error) {
	if len(lease.Recipe) != 64 || len(lease.Hosts) == 0 || len(lease.Hosts) > maxProxyLeaseHosts || lease.Expires == 0 {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	for _, host := range lease.Hosts {
		if _, _, ok := SplitLeaseHost(host); !ok {
			return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
	}
	raw, err := json.Marshal(lease)
	if err != nil {
		return "", fmt.Errorf("encode proxy lease: %w", err)
	}
	return auth.Sign(priv, proxyLeasePurpose, raw) //nolint:wrapcheck // the signer error carries its reason
}

// OpenProxyLease verifies the signature and the expiry of a presented lease.
func OpenProxyLease(pub ed25519.PublicKey, token string, now time.Time) (ProxyLease, error) {
	parsed, err := auth.Parse(token)
	if err != nil || parsed.Purpose != proxyLeasePurpose {
		return ProxyLease{}, herrors.New(herrors.CodeUnauthorized, "err.token")
	}
	if err := parsed.Verify(pub); err != nil {
		return ProxyLease{}, err //nolint:wrapcheck // the token error carries its reason
	}
	var lease ProxyLease
	if json.Unmarshal(parsed.Payload, &lease) != nil || len(lease.Hosts) == 0 || len(lease.Hosts) > maxProxyLeaseHosts {
		return ProxyLease{}, herrors.New(herrors.CodeUnauthorized, "err.token")
	}
	if now.Unix() >= lease.Expires {
		return ProxyLease{}, herrors.New(herrors.CodeUnauthorized, "err.token").With("reason", "expired") //nolint:wrapcheck // the typed error carries its reason
	}
	return lease, nil
}

// SplitLeaseHost parses one host:port lease entry. A leading dot admits the
// domain and its subdomains; wildcards do not exist.
func SplitLeaseHost(entry string) (string, string, bool) {
	host, port, err := net.SplitHostPort(entry)
	if err != nil || host == "" || len(entry) > 260 {
		return "", "", false
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", "", false
	}
	return strings.ToLower(host), port, true
}

// Allows reports whether the lease admits a CONNECT to host:port. A leading
// dot entry admits the domain itself and every subdomain.
func (l ProxyLease) Allows(host, port string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, entry := range l.Hosts {
		leaseHost, leasePort, ok := SplitLeaseHost(entry)
		if !ok || leasePort != port {
			continue
		}
		if suffix, sub := strings.CutPrefix(leaseHost, "."); sub {
			if host == suffix || strings.HasSuffix(host, "."+suffix) {
				return true
			}
			continue
		}
		if host == leaseHost {
			return true
		}
	}
	return false
}
