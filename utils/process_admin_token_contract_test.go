package utils

import (
	"bytes"
	"testing"
)

func TestProcessAdminTokenDetectionDoesNotDuplicateSecretIntoLog(t *testing.T) {
	for _, token := range []string{"/setup 123456", "/auth 654321"} {
		t.Run(token[:5], func(t *testing.T) {
			var writer bytes.Buffer
			process := &Process{roomID: 51001, serverType: "tshock", logWriter: &writer}
			process.captureAdminToken("TShock generated " + token)
			if writer.Len() != 0 {
				t.Fatalf("process duplicated admin token into log: %q", writer.String())
			}
			if !adminTokenOutputPattern.MatchString("TShock generated " + token) {
				t.Fatalf("admin token pattern did not recognize %q", token)
			}
		})
	}
}
