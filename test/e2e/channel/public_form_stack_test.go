//go:build hhube2e

package channel

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/shared/endpoints"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/peertls"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

type publicFormStack struct {
	bot                           publicTelegram
	origin, pin, channelContainer string
	ca                            []byte
	submissions                   chan []byte
}

func startPublicFormStack(t *testing.T) *publicFormStack {
	t.Helper()
	host := dockerTestAddress(t)
	certificate, ca, pin := fixtureCertificate(t, host, "api.telegram.org")
	s := &publicFormStack{ca: ca, pin: pin, submissions: make(chan []byte, 4), channelContainer: "proof-telegram-" + Nonce}
	s.bot.chat = time.Now().UnixMilli()
	s.bot.firstID = s.bot.chat * 1000
	formIngress := "proof-ingress-" + Nonce
	page := serveFixture(t, publicIngress(t, formIngress, s.submissions), &certificate, "0.0.0.0:0")
	s.origin = "https://" + net.JoinHostPort(host.String(), fixturePort(t, page))
	bot := serveFixture(t, &s.bot, &certificate, "0.0.0.0:0")
	proxy := serveFixture(t, telegramTunnel(bot.Listener.Addr().String()), nil, "0.0.0.0:0")
	broker := serveFixture(t, http.HandlerFunc(telegramBroker), nil, "0.0.0.0:0")
	proofEndpoints, err := endpoints.Parse(EndpointEnv())
	if err != nil {
		t.Fatal(err)
	}
	relayCredentialTLS(t, proofEndpoints["credential-broker"])
	proofEndpoints["credential-broker"] = "http://" + net.JoinHostPort(host.String(), fixturePort(t, broker))
	startPublicIngress(t, formIngress, s.origin)
	s.startTelegram(t, proofEndpoints.String(), net.JoinHostPort(host.String(), fixturePort(t, proxy)))
	return s
}

func dockerTestAddress(t *testing.T) net.IP {
	t.Helper()
	container, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	template := fmt.Sprintf("{{(index .NetworkSettings.Networks %q).IPAddress}}", StackName())
	raw := DockerOutput(t, "inspect", "--format", template, container)
	ip := net.ParseIP(strings.TrimSpace(string(raw)))
	if ip == nil {
		t.Fatal("public form test needs the isolated Docker test network")
	}
	return ip
}

func fixtureCertificate(t *testing.T, ip net.IP, host string) (tls.Certificate, []byte, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute),
		NotAfter: time.Now().Add(time.Hour), DNSNames: []string{host},
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if ip != nil {
		cert.IPAddresses = []net.IP{ip}
	}
	data, err := x509.CreateCertificate(rand.Reader, cert, cert, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(der)
	return tls.Certificate{Certificate: [][]byte{data}, PrivateKey: key},
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: data}), base64.StdEncoding.EncodeToString(hash[:])
}

func serveFixture(t *testing.T, handler http.Handler, cert *tls.Certificate, address string) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	if err := server.Listener.Close(); err != nil {
		t.Fatal(err)
	}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	server.Listener = listener
	if cert == nil {
		server.Start()
	} else {
		server.TLS = &tls.Config{Certificates: []tls.Certificate{*cert}, MinVersion: tls.VersionTLS13}
		server.StartTLS()
	}
	t.Cleanup(server.Close)
	return server
}

func fixturePort(t *testing.T, server *httptest.Server) string {
	t.Helper()
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func fixtureProxy(t *testing.T, target string) *httputil.ReverseProxy {
	t.Helper()
	address, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(address)
	proxy.Transport = &http.Transport{ResponseHeaderTimeout: 8 * time.Second, Proxy: nil}
	return proxy
}

func publicIngress(t *testing.T, name string, capture chan<- []byte) http.Handler {
	proxy := fixtureProxy(t, "http://"+name+":9000")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.Count(r.URL.Path, "/") == 2 {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, httpapi.MaxBody))
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			select {
			case capture <- body:
			default:
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		proxy.ServeHTTP(w, r)
	})
}

func telegramBroker(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && r.URL.Path == "/v1/Acquire" {
		httpapi.WriteJSON(w, cv1.AcquireResp{Fields: map[string]string{"value": formBotToken}})
		return
	}
	http.NotFound(w, r)
}

// The separate bot-token fixture handles HTTP. A blind relay preserves the application's TLS peers for form opening.
func relayCredentialTLS(t *testing.T, address string) {
	t.Helper()
	peer, err := url.Parse(address)
	if err != nil || peer.Hostname() == "" {
		t.Fatal("public form fixture needs a broker endpoint")
	}
	target := net.JoinHostPort(peer.Hostname(), peertls.Port)
	ctx := t.Context()
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "0.0.0.0:"+peertls.Port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go relayBrokerConn(ctx, conn, target)
		}
	}()
}

func relayBrokerConn(ctx context.Context, conn net.Conn, target string) {
	defer conn.Close() //nolint:errcheck // test relay, always close on exit
	upstream, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", target)
	if err != nil {
		return
	}
	defer upstream.Close() //nolint:errcheck // test relay, always close on exit
	stop := context.AfterFunc(ctx, func() { _ = upstream.Close() })
	defer stop()
	go func() { _, _ = io.Copy(upstream, conn) }()
	_, _ = io.Copy(conn, upstream)
}

func telegramTunnel(bot string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "api.telegram.org:443" {
			http.NotFound(w, r)
			return
		}
		up, err := (&net.Dialer{Timeout: time.Second}).DialContext(r.Context(), "tcp", bot)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer up.Close()
		conn, wire, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := wire.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil || wire.Flush() != nil {
			return
		}
		go func() {
			_, _ = io.Copy(up, wire)
			_ = up.Close()
		}()
		_, _ = io.Copy(conn, up)
	})
}

func startPublicIngress(t *testing.T, name, origin string) {
	t.Helper()
	stock := StackContainer("ingress-gateway")
	image := strings.TrimSpace(string(DockerOutput(t, "inspect", "--format", "{{.Image}}", stock)))
	DockerOutput(t, "run", "-d", "--name", name, "--network", StackName(), "--pull", "never", "--memory", "96m", "--pids-limit", "64",
		"--volumes-from", stock+":ro", "-e", "HHUB_SUB=ingress-gateway",
		"-e", "HHUB_KEYS=/etc/hhub", "-e", "HHUB_ENDPOINTS="+EndpointEnv(), "-e", "HHUB_FORM_ORIGIN="+origin, image)
	t.Cleanup(func() { DockerOutput(t, "rm", "-f", name) })
	waitPublicService(t, name)
}

func (s *publicFormStack) startTelegram(t *testing.T, endpointTable, proxy string) {
	t.Helper()
	stock := StackContainer("channel-hub")
	image := strings.TrimSpace(string(DockerOutput(t, "inspect", "--format", "{{.Image}}", stock)))
	DockerOutput(t, "stop", stock)
	t.Cleanup(func() { DockerOutput(t, "start", stock) })
	DockerOutput(t, "create", "--name", s.channelContainer, "--network", StackName(), "--network-alias", "channel-hub",
		"--pull", "never", "--memory", "128m", "--pids-limit", "64",
		"--volumes-from", stock+":ro", "-e", "HHUB_SUB=channel-hub", "-e", "HHUB_KEYS=/etc/hhub",
		"-e", "HHUB_DSN=postgres://channel_hub@postgres:5432/channel_hub?sslmode=disable",
		"-e", "HHUB_ENDPOINTS="+endpointTable, "-e", "HHUB_FORM_ORIGIN="+s.origin,
		"-e", "HTTPS_PROXY=http://"+proxy, "-e", "SSL_CERT_FILE=/tmp/telegram-test-ca.pem", image)
	t.Cleanup(func() { DockerOutput(t, "rm", "-f", s.channelContainer) })
	cert := filepath.Join(t.TempDir(), "telegram-test-ca.pem")
	if err := os.WriteFile(cert, s.ca, 0o644); err != nil {
		t.Fatal(err)
	}
	DockerOutput(t, "cp", cert, s.channelContainer+":/tmp/telegram-test-ca.pem")
	DockerOutput(t, "start", s.channelContainer)
	waitPublicService(t, s.channelContainer)
}

func waitPublicService(t *testing.T, name string) {
	t.Helper()
	client := &http.Client{Timeout: time.Second}
	testkit.Poll(t, 20*time.Second, 200*time.Millisecond, func() bool {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+name+":9000/healthz", nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		return err == nil && res.Body.Close() == nil && res.StatusCode == 200
	})
}
