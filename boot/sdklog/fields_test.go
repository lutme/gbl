// Copyright 2026-present lutme. All rights reserved.
// Use of this source code is governed by a MIT style
// license that can be found in the LICENSE file.

package sdklog

import "testing"

func TestNestedCredentialFields(t *testing.T) {
	for _, name := range []string{"storage.oss.access-key-secret", "headers.AUTHORIZATION", "user.refresh_token", "proxy-authorization", "api key", "source.DSN"} {
		if !SensitiveField(name) {
			t.Errorf("unprotected field %s", name)
		}
	}
	if SensitiveField("events.count") {
		t.Fatal("unexpected redaction")
	}
}
