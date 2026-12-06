package svc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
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
		t.Cleanup(func() { _ = conn.Close() }) //nolint:errcheck // test teardown
	}
	if err == nil || !strings.Contains(err.Error(), "permitted addresses") {
		t.Fatalf("account origin reached private dial: %v", err)
	}
}

func leaseToken(t *testing.T, priv ed25519.PrivateKey, hosts []string) string {
	t.Helper()
	token, err := ev1.MintProxyLease(priv, ev1.ProxyLease{
		Recipe: strings.Repeat("a", 64), Hosts: hosts, Expires: time.Now().Add(time.Minute).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestConnectProxyRefusesWithoutLeaseOrListing(t *testing.T) {
	t.Parallel()
	pub, priv := proxyKeys(t)
	handler := connectProxyDial(pub, time.Now, dialLeased(nil))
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
		{"unlisted host", "other.example.com:443", leaseToken(t, priv, []string{"api.example.com:443"}), http.StatusForbidden},
		{"unlisted port", "api.example.com:8443", leaseToken(t, priv, []string{"api.example.com:443"}), http.StatusForbidden},
		{"bad authority", "no-port", leaseToken(t, priv, []string{"api.example.com:443"}), http.StatusForbidden},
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
	defer upstream.Close() //nolint:errcheck // test teardown
	defer peer.Close()     //nolint:errcheck // test teardown
	pub, priv := proxyKeys(t)
	dialed := make(chan string, 1)
	dial := func(_ context.Context, host, port string, _ bool) (net.Conn, error) {
		dialed <- host + ":" + port
		return upstream, nil
	}
	server := httptest.NewUnstartedServer(connectProxyDial(pub, time.Now, dial))
	server.Start()
	t.Cleanup(server.Close)
	conn, reader := openConnectTunnel(t, server, leaseToken(t, priv, []string{"api.example.com:443"}))
	defer conn.Close() //nolint:errcheck // test teardown
	if target := <-dialed; target != "api.example.com:443" {
		t.Fatalf("proxy dialed %q", target)
	}
	go func() {
		buf := make([]byte, 4)
		if _, err := io.ReadFull(peer, buf); err == nil && string(buf) == "ping" {
			io.Copy(peer, io.MultiReader(strings.NewReader("pong"), bytes.NewReader(make([]byte, maxTunnelBytes)))) //nolint:errcheck // tunnel closes on budget
		}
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
}

func openConnectTunnel(t *testing.T, server *httptest.Server, token string) (net.Conn, *bufio.Reader) {
	t.Helper()
	proxyAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("lease:"+token))
	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(server.URL, "http://"), time.Second)
	if err != nil {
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
