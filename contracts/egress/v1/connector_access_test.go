package v1

import "testing"

// A peer header carries a public protocol version, never a credential, so the
// reviewed set stays narrow and never shadows a credential header.
func TestPeerHeadersStayPublicAndNeverShadowACredential(t *testing.T) {
	t.Parallel()
	credential := map[string]string{"Authorization": "api_key"}
	if !validPeerHeaders(map[string]string{"Notion-Version": "2022-06-28"}, credential) {
		t.Fatal("the reviewed public version header was refused")
	}
	if !validPeerHeaders(nil, credential) {
		t.Fatal("an access without peer headers was refused")
	}
	refused := []map[string]string{
		{"Authorization": "2022-06-28"},
		{"X-Api-Key": "2022-06-28"},
		{"Notion-Version": "secret-value"},
		{"Notion-Version": ""},
	}
	for _, peer := range refused {
		if validPeerHeaders(peer, credential) {
			t.Fatalf("%v was accepted as a public peer header", peer)
		}
	}
	if validPeerHeaders(map[string]string{"Notion-Version": "2022-06-28"},
		map[string]string{"Notion-Version": "api_key"}) {
		t.Fatal("a peer header shadowed a credential header")
	}
}
