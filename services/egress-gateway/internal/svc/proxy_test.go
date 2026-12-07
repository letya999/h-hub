package svc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func proxyKeys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestAccountOriginLeaseRefusesPrivatePeerEvenWhenInstalled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	dial := dialLeased(map[string]bool{"connect=10.0.0.1:443": true})
	conn, err := dial(ctx, "10.0.0.1", "443", true)
	if conn != nil {
		t.Cleanup(func() { _ = conn.Close() })
	}
	if err == nil || !strings.Contains(err.Error(), "permitted addresses") {
		t.Fatalf("account origin reached private dial: %v", err)
	}
}

func leaseToken(t *testing.T, leases *ProxyLeases, pub ed25519.PublicKey, priv ed25519.PrivateKey, hosts []string) string {
	t.Helper()
	token, err := ev1.MintProxyLease(priv, ev1.ProxyLease{
		Recipe: strings.Repeat("a", 64), Call: t.Name(), Hosts: hosts, Expires: time.Now().Add(time.Minute).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	creds := Credentials{ProxyLeases: leases, Reviewer: pub}
	if _, err := creds.controlProxyLease(t.Context(), ev1.ProxyLeaseControl{Token: token, Action: ev1.OpenProxyLeaseAction}); err != nil {
		t.Fatal(err)
	}
	return token
}

func TestConnectProxyRefusesWithoutLeaseOrListing(t *testing.T) {
	t.Parallel()
	pub, priv := proxyKeys(t)
	leases := NewProxyLeases()
	handler := connectProxyDial(leases, dialLeased(nil))
	connect := func(target, token string) *http.Request {
		r := httptest.NewRequest(http.MethodConnect, "//"+target, nil)
		r.Host = target
		if token != "" {
			r.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("lease:"+token)))
		}
		return r
	}
	for _, tc := range []struct {
		name, target, token string
		want                int
	}{
		{"missing token", "api.example.com:443", "", http.StatusProxyAuthRequired},
		{"forged token", "api.example.com:443", "hhub_connector-egress.forged.sig", http.StatusProxyAuthRequired},
		{"unlisted host", "other.example.com:443", leaseToken(t, leases, pub, priv, []string{"api.example.com:443"}), http.StatusForbidden},
		{"unlisted port", "api.example.com:8443", leaseToken(t, leases, pub, priv, []string{"api.example.com:443"}), http.StatusForbidden},
		{"bad authority", "no-port", leaseToken(t, leases, pub, priv, []string{"api.example.com:443"}), http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, connect(tc.target, tc.token))
			if recorder.Code != tc.want || tc.want == http.StatusProxyAuthRequired && recorder.Header().Get("Proxy-Authenticate") == "" {
				t.Fatalf("%s: got %d want %d", tc.name, recorder.Code, tc.want)
			}
		})
	}
	plain := httptest.NewRecorder()
	handler.ServeHTTP(plain, httptest.NewRequest(http.MethodGet, "http://api.example.com/", nil))
	if plain.Code != http.StatusMethodNotAllowed {
		t.Fatalf("plain proxying got %d", plain.Code)
	}
}

func TestConnectProxyTunnelsBytesBothWays(t *testing.T) {
	t.Parallel()
	upstream, peer := net.Pipe()
	defer upstream.Close()
	defer peer.Close()
	pub, priv := proxyKeys(t)
	leases := NewProxyLeases()
	dialed := make(chan string, 1)
	dial := func(_ context.Context, host, port string, _ bool) (net.Conn, error) {
		dialed <- host + ":" + port
		return upstream, nil
	}
	server := httptest.NewUnstartedServer(connectProxyDial(leases, dial))
	server.Start()
	t.Cleanup(server.Close)
	conn, reader := openConnectTunnel(t, server, leaseToken(t, leases, pub, priv, []string{"api.example.com:443"}))
	defer conn.Close()
	if target := <-dialed; target != "api.example.com:443" {
		t.Fatalf("proxy dialed %q", target)
	}
	peerDone := make(chan error, 1)
	go func() {
		buf := make([]byte, 4)
		if _, err := io.ReadFull(peer, buf); err == nil && string(buf) == "ping" {
			_, err := io.Copy(peer, io.MultiReader(strings.NewReader("pong"), bytes.NewReader(make([]byte, maxTunnelBytes))))
			peerDone <- err
			return
		}
		peerDone <- errors.New("fixture did not receive ping")
	}()
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(reader, buf); err != nil || string(buf) != "pong" {
		t.Fatalf("tunnel did not relay: %q %v", buf, err)
	}
	if n, err := io.Copy(io.Discard, reader); err != nil || n != maxTunnelBytes-4 {
		t.Fatalf("tunnel downstream exceeded its byte budget: %d %v", n, err)
	}
	select {
	case err := <-peerDone:
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("fixture peer did not close at the byte cap: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("fixture peer remained open after the byte cap")
	}
}

func TestLeaseExpiresWithCall(t *testing.T) {
	t.Parallel()
	upstream, peer := net.Pipe()
	t.Cleanup(func() { peer.Close() })
	pub, priv := proxyKeys(t)
	leases := NewProxyLeases()
	creds := Credentials{ProxyLeases: leases, Reviewer: pub}
	token := leaseToken(t, leases, pub, priv, []string{"api.example.com:443"})
	var dials atomic.Int32
	server := httptest.NewServer(connectProxyDial(leases, func(context.Context, string, string, bool) (net.Conn, error) {
		dials.Add(1)
		return upstream, nil
	}))
	t.Cleanup(server.Close)
	client, reader := openConnectTunnel(t, server, token)
	if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	request := ev1.ProxyLeaseControl{Token: token, Action: ev1.CloseProxyLease}
	if _, err := creds.controlProxyLease(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("finishing the operation did not close its active tunnel: %v", err)
	}
	replay := httptest.NewRequest(http.MethodConnect, "//api.example.com:443", nil)
	replay.Host = "api.example.com:443"
	replay.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("lease:"+token)))
	status := httptest.NewRecorder()
	server.Config.Handler.ServeHTTP(status, replay)
	if status.Code != http.StatusProxyAuthRequired || dials.Load() != 1 {
		t.Fatalf("closed lease may still reach upstream: status %d, dials %d", status.Code, dials.Load())
	}
	request.Action = ev1.OpenProxyLeaseAction
	if _, err := creds.controlProxyLease(t.Context(), request); herrors.CodeOf(err) != herrors.CodeStale {
		t.Fatalf("the completed operation reopened its lease: %v", err)
	}
}

func openConnectTunnel(t *testing.T, server *httptest.Server, token string) (net.Conn, *bufio.Reader) {
	t.Helper()
	proxyAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("lease:"+token))
	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(server.URL, "http://"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(conn, "CONNECT api.example.com:443 HTTP/1.1\r\nHost: api.example.com:443\r\nProxy-Authorization: %s\r\n\r\n", proxyAuth); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	status, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(status, "200") {
		t.Fatalf("tunnel not established: %q %v", status, err)
	}
	if blank, err := reader.ReadString('\n'); err != nil || blank != "\r\n" {
		t.Fatalf("tunnel head did not terminate: %q %v", blank, err)
	}
	return conn, reader
}
