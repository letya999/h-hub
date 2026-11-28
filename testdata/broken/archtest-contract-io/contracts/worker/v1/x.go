package v1

import "os"

func hiddenInput() ([]byte, error) {
	return os.ReadFile("/usr/share/hhub/descriptor.yaml")
}
