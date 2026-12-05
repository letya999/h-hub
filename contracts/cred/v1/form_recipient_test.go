package v1

import (
	"testing"

	"github.com/letya999/h-hub/shared/testkit"
)

func TestUnbrandedFormRecipientIsValidOnlyWithConfirmation(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-recipient-approval.exact-address")
	destination := "https://api.example/mcp"
	if !((FormRecipient{Authority: "https://api.example", Confirm: true}).Valid(destination)) {
		t.Fatal("an explicitly confirmed unbranded recipient was invalid")
	}
	if (FormRecipient{Authority: "https://api.example"}).Valid(destination) {
		t.Fatal("an unbranded recipient without confirmation was valid")
	}
	if (FormRecipient{Authority: "https://other.example", Confirm: true}).Valid(destination) {
		t.Fatal("a confirmed recipient escaped its exact authority")
	}
	if !((FormRecipient{Authority: "https://api.example", Provider: "Example"}).Valid(destination)) {
		t.Fatal("a branded recipient with a valid provider label was invalid")
	}
}
