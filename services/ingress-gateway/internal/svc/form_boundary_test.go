package svc

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestCredentialFormPOSTsHaveIPAndRequestBudgets(t *testing.T) {
	t.Parallel()
	const origin = "https://forms.example"
	h := Mux(nil, "", origin, nil)
	for n := range formPOSTPerIP + 1 {
		path := fmt.Sprintf("%s/connector-form/req-fixture-%04d/view", origin, n)
		r := httptest.NewRequest(http.MethodPost, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if n == formPOSTPerIP && (w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60") {
			t.Fatalf("one IP exceeded the quota across requests: %d", w.Code)
		}
	}
	var limits formPOSTLimits
	start := time.Now()
	for n := range formPOSTPerRequest {
		ip := netip.AddrFrom4([4]byte{192, 0, 2, byte(n)})
		if !limits.admit(ip, "req-form", start) {
			t.Fatalf("quota was exhausted early at attempt %d", n+1)
		}
	}
	ip := netip.MustParseAddr("198.51.100.1")
	if limits.admit(ip, "req-form", start) || !limits.admit(ip, "req-form", start.Add(formPOSTWindow)) {
		t.Fatal("request quota failed to limit multiple IPs or reset after its window")
	}
}
