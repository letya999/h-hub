package svc

import (
	"encoding/base64"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/skip2/go-qrcode"
)

func deviceQR(prompt *cv1.DevicePrompt) string {
	if prompt == nil || prompt.VerificationURIComplete == "" {
		return ""
	}
	png, err := qrcode.Encode(prompt.VerificationURIComplete, qrcode.Medium, 256)
	if err != nil {
		return "" // The verified address and user code remain visible.
	}
	return base64.StdEncoding.EncodeToString(png)
}
