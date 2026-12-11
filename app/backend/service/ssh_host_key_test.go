package service

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestSSHHostKeyCallbackRejectsInvalidPin(t *testing.T) {
	// 43 'A's encode a 32-byte zero digest. Changing the final 'A' to 'B'
	// sets unused trailing bits without changing the decoded digest.
	digest := strings.Repeat("A", 43)
	for _, tc := range []struct {
		name, wantErr string
		value         any
	}{
		{"null", "must be a string", nil},
		{"boolean", "must be a string", false},
		{"number", "must be a string", float64(123)},
		{"missing prefix", "expected SHA256:", digest},
		{"wrong prefix case", "expected SHA256:", "sha256:" + digest},
		{"missing digest", "expected SHA256:", "SHA256:"},
		{"short digest", "expected SHA256:", "SHA256:" + digest[:42]},
		{"long digest", "expected SHA256:", "SHA256:" + digest + "A"},
		{"padding", "expected SHA256:", "SHA256:" + digest + "="},
		{"URL-safe alphabet", "expected SHA256:", "SHA256:-" + digest[1:]},
		{"embedded newline", "expected SHA256:", "SHA256:" + digest[:10] + "\n" + digest[10:]},
		{"nonzero trailing bits", "expected SHA256:", "SHA256:" + digest[:42] + "B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callback, err := sshHostKeyCallback(map[string]any{"ssh_host_fingerprint": tc.value})
			if callback != nil || err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("callback present = %t, error = %v; want nil callback and error containing %q", callback != nil, err, tc.wantErr)
			}
		})
	}
}

func TestSSHHostKeyCallbackChecksPin(t *testing.T) {
	const host = "bastion.test:22"
	trusted := newSSHHostKeyForPinTest(t)
	other := newSSHHostKeyForPinTest(t)
	pin := ssh.FingerprintSHA256(trusted)
	callback, err := sshHostKeyCallback(map[string]any{"ssh_host_fingerprint": " \t" + pin + "\r\n"})
	if err != nil || callback == nil {
		t.Fatalf("could not create callback for a valid pin: %v", err)
	}
	if err := callback(host, nil, other); err == nil || !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Fatalf("untrusted first key: got %v, want fingerprint mismatch", err)
	}
	if err := callback(host, nil, trusted); err != nil {
		t.Fatalf("matching host key rejected: %v", err)
	}
	if err := callback(host, nil, other); err == nil {
		t.Fatal("different host key accepted after a successful match")
	}
	if err := callback(host, nil, nil); err == nil {
		t.Fatal("missing host key accepted for a pinned connection")
	}
}

func TestSSHHostKeyCallbackLegacy(t *testing.T) {
	keys := []ssh.PublicKey{newSSHHostKeyForPinTest(t), newSSHHostKeyForPinTest(t)}
	for _, tc := range []struct {
		name string
		conn map[string]any
	}{
		{"absent", map[string]any{"ssh_host": "bastion.test"}},
		{"empty", map[string]any{"ssh_host_fingerprint": ""}},
		{"whitespace", map[string]any{"ssh_host_fingerprint": " \t\r\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callback, err := sshHostKeyCallback(tc.conn)
			if err != nil || callback == nil {
				t.Fatalf("could not create legacy callback: %v", err)
			}
			for _, key := range keys {
				if err := callback("bastion.test:22", nil, key); err != nil {
					t.Fatalf("legacy callback rejected a host key: %v", err)
				}
			}
		})
	}
}

func newSSHHostKeyForPinTest(t *testing.T) ssh.PublicKey {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return key
}
