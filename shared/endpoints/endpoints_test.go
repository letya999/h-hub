package endpoints

import "testing"

func TestParseRoundTrip(t *testing.T) {
	t.Parallel()
	in := "task-engine=http://tasks:9000 credential-broker=http://broker-a:9000"
	table, err := Parse(in)
	if err != nil {
		t.Fatal(err)
	}
	if table["credential-broker"] != "http://broker-a:9000" || table["task-engine"] != "http://tasks:9000" {
		t.Fatalf("unexpected table %#v", table)
	}
	if got := table.String(); got != "credential-broker=http://broker-a:9000 task-engine=http://tasks:9000" {
		t.Fatalf("round trip %q", got)
	}
}

func TestRequiredRejectsMissingAndMalformed(t *testing.T) {
	t.Parallel()
	if _, err := Required("credential-broker=http://broker:9000", "credential-broker", "task-engine"); err == nil {
		t.Fatal("missing endpoint accepted")
	}
	if _, err := Parse("credential-broker=http://broker:9000/path"); err == nil {
		t.Fatal("endpoint path accepted")
	}
	if _, err := Parse("credential-broker=http://broker:9000 credential-broker=http://other:9000"); err == nil {
		t.Fatal("duplicate endpoint accepted")
	}
}
