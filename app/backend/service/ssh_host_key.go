package service

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"

	"golang.org/x/crypto/ssh"
)

// sshHostKeyCallback keeps legacy unverified SSH only for absent or blank pins.
func sshHostKeyCallback(conn map[string]any) (ssh.HostKeyCallback, error) {
	value, exists := conn["ssh_host_fingerprint"]
	if !exists {
		return ssh.InsecureIgnoreHostKey(), nil
	}
	pin, ok := value.(string)
	if !ok {
		return nil, errors.New("SSH host fingerprint (ssh_host_fingerprint) must be a string")
	}
	pin = strings.TrimSpace(pin)
	if pin == "" {
		return ssh.InsecureIgnoreHostKey(), nil
	}

	const formatError = "invalid SSH host fingerprint: expected SHA256: followed by an unpadded base64 SHA-256 digest"
	encoded, ok := strings.CutPrefix(pin, "SHA256:")
	if !ok || len(encoded) != base64.RawStdEncoding.EncodedLen(sha256.Size) {
		return nil, errors.New(formatError)
	}
	digest, err := base64.RawStdEncoding.DecodeString(encoded)
	// Re-encode to reject non-canonical encodings, including nonzero trailing bits.
	if err != nil || len(digest) != sha256.Size || base64.RawStdEncoding.EncodeToString(digest) != encoded {
		return nil, errors.New(formatError)
	}

	return func(hostname string, _ net.Addr, key ssh.PublicKey) error {
		if key == nil {
			return fmt.Errorf("SSH host key missing for %q", hostname)
		}
		if ssh.FingerprintSHA256(key) != pin {
			return fmt.Errorf("SSH host key fingerprint mismatch for %q", hostname)
		}
		return nil
	}, nil
}
