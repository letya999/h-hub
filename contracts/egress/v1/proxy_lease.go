package v1

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// ProxyLease gives one worker operation access to the reviewed hosts.
// Tool-hub signs it, and egress registers and releases it for that call.
type ProxyLease struct {
	Recipe     string   `json:"recipe"`
	Call       string   `json:"call"`
	Hosts      []string `json:"hosts"`
	Expires    int64    `json:"expires"`
	PublicOnly bool     `json:"public_only,omitempty"`
}

const proxyLeasePurpose = "connector-egress"
const (
	maxProxyLeaseHosts      = 64
	maxProxyLeaseCallBytes  = 256
	minProxyLeaseIPv4Prefix = 20
	minProxyLeaseIPv6Prefix = 32
)

// MintProxyLease signs the lease reviewed at launch. The host list is copied
// from the approved recipe, never negotiated with the worker.
func MintProxyLease(priv ed25519.PrivateKey, lease ProxyLease) (string, error) {
	if !validProxyLease(lease) {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	raw, err := json.Marshal(lease)
	if err != nil {
		return "", fmt.Errorf("encode proxy lease: %w", err)
	}
	wrappedValue, operationErr := auth.Sign(priv, proxyLeasePurpose, raw)
	return wrappedValue, herrors.Context("mint proxy lease", operationErr)
}

func validProxyLease(lease ProxyLease) bool {
	if len(lease.Recipe) != 64 || lease.Call == "" || len(lease.Call) > maxProxyLeaseCallBytes ||
		len(lease.Hosts) == 0 || len(lease.Hosts) > maxProxyLeaseHosts || lease.Expires == 0 {
		return false
	}
	for _, host := range lease.Hosts {
		if _, _, ok := SplitLeaseHost(host); !ok {
			return false
		}
	}
	return true
}

// OpenProxyLease verifies the signature and the expiry of a presented lease.
func OpenProxyLease(pub ed25519.PublicKey, token string, now time.Time) (ProxyLease, error) {
	parsed, err := auth.Parse(token)
	if err != nil || parsed.Purpose != proxyLeasePurpose {
		return ProxyLease{}, herrors.New(herrors.CodeUnauthorized, "err.token")
	}
	if err := parsed.Verify(pub); err != nil {
		return ProxyLease{}, herrors.Context("open proxy lease", err)
	}
	var lease ProxyLease
	if json.Unmarshal(parsed.Payload, &lease) != nil || !validProxyLease(lease) {
		return ProxyLease{}, herrors.New(herrors.CodeUnauthorized, "err.token")
	}
	if now.Unix() >= lease.Expires {
		return ProxyLease{}, herrors.New(herrors.CodeUnauthorized, "err.token").With("reason", "expired")
	}
	if now.Add(ProxyLeaseLifetime).Unix() < lease.Expires {
		return ProxyLease{}, herrors.New(herrors.CodeUnauthorized, "err.token")
	}
	return lease, nil
}

// SplitLeaseHost parses one host:port lease entry. A leading dot admits the
// domain and its subdomains. CIDR entries authorize IP literals only.
func SplitLeaseHost(entry string) (string, string, bool) {
	host, port, err := net.SplitHostPort(entry)
	if err != nil || host == "" || len(entry) > 260 {
		return "", "", false
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", "", false
	}
	if strings.Contains(host, "/") {
		prefix, ok := leasePrefix(host)
		if !ok {
			return "", "", false
		}
		host = prefix.String()
	}
	return strings.ToLower(host), port, true
}

func leasePrefix(host string) (netip.Prefix, bool) {
	prefix, err := netip.ParsePrefix(host)
	if err != nil || prefix.Addr().Is4In6() {
		return netip.Prefix{}, false
	}
	minBits := minProxyLeaseIPv6Prefix
	if prefix.Addr().Is4() {
		minBits = minProxyLeaseIPv4Prefix
	}
	return prefix.Masked(), prefix.Bits() >= minBits
}

// Allows reports whether the lease admits a CONNECT to host:port. A leading
// dot entry admits the domain itself and every subdomain.
func (l ProxyLease) Allows(host, port string) bool {
	address, addrErr := netip.ParseAddr(host)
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
			return !strings.Contains(leaseHost, "/")
		}
		if prefix, err := netip.ParsePrefix(leaseHost); err == nil && addrErr == nil && prefix.Contains(address.Unmap()) {
			return true
		}
	}
	return false
}
