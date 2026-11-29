package v1

import "regexp"

var cliRef = regexp.MustCompile(`^cred://builtin/platform/cli-[a-z0-9][a-z0-9-]{0,58}$`)

// CLIRef identifies an installation credential reserved for a reviewed CLI worker.
func CLIRef(ref string) bool { return cliRef.MatchString(ref) }
