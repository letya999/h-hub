package svc

import (
	"bufio"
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

func leaseToken(t *testing.T, priv ed25519.PrivateKey, hosts []string) string {
	t.Helper()
	token, err := ev1.MintProxyLease(priv, ev1.ProxyLease{
		Recipe:  "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Hosts:   hosts,
		Expires: time.Now().Add(time.Minute).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestConnectProxyRefusesWithoutLeaseOrListing(t *testing.T) {
	t.Parallel()
	pub, priv := proxyKeys(t)
	handler := connectProxy(pub, time.Now)
	connect := func(target, token string) *http.Request {
		r := httptest.NewRequest(http.MethodConnect, "//"+target, nil)
		r.Host = target
		if token != "" {
			r.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("lease:"+token)))
		}
		return r
	}
	cases := []struct {
		name   string
		target string
		token  string
		want   int
	}{
		{"missing token", "api.example.com:443", "", http.StatusProxyAuthRequired},
		{"forged token", "api.example.com:443", "hhub_connector-egress.forged.sig", http.StatusProxyAuthRequired},
		{"unlisted host", "other.example.com:443", leaseToken(t, priv, []string{"api.example.com:443"}), http.StatusForbidden},
		{"unlisted port", "api.example.com:8443", leaseToken(t, priv, []string{"api.example.com:443"}), http.StatusForbidden},
		{"bad authority", "no-port", leaseToken(t, priv, []string{"api.example.com:443"}), http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, connect(tc.target, tc.token))
			if recorder.Code != tc.want {
				t.Fatalf("%s: got %d want %d", tc.name, recorder.Code, tc.want)
			}
		})
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "http://api.example.com/", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("plain proxying got %d", recorder.Code)
	}
}

func TestConnectProxyTunnelsBytesBothWays(t *testing.T) {
	t.Parallel()
	upstream, peer := net.Pipe()
	defer upstream.Close() //nolint:errcheck // test teardown
	defer peer.Close()     //nolint:errcheck // test teardown
	pub, priv := proxyKeys(t)
	dialed := make(chan string, 1)
	dial := func(_ context.Context, host, port string) (net.Conn, error) {
		dialed <- host + ":" + port
		return upstream, nil
	}
	server := httptest.NewUnstartedServer(connectProxyDial(pub, time.Now, dial))
	server.Start()
	defer server.Close()
	conn, reader := openConnectTunnel(t, server, leaseToken(t, priv, []string{"api.example.com:443"}))
	defer conn.Close() //nolint:errcheck // test teardown
	if target := <-dialed; target != "api.example.com:443" {
		t.Fatalf("proxy dialed %q", target)
	}
	go func() {
		buf := make([]byte, 4)
		if _, err := io.ReadFull(peer, buf); err == nil && string(buf) == "ping" {
			peer.Write([]byte("pong")) //nolint:errcheck // test echo
		}
	}()
	if _, err := fmt.Fprintf(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(reader, buf); err != nil || string(buf) != "pong" {
		t.Fatalf("tunnel did not relay: %q %v", buf, err)
	}
}

func openConnectTunnel(t *testing.T, server *httptest.Server, token string) (net.Conn, *bufio.Reader) {
	t.Helper()
	proxyAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("lease:"+token))
	conn, err := net.Dial("tcp", strings.TrimPrefix(server.URL, "http://"))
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
