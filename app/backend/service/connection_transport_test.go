package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"golang.org/x/crypto/ssh"
)

func TestSetConnectTLSOverSSH(t *testing.T) {
	tlsConfig, caFile := transportTestTLS(t)
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.TLS(tlsConfig))
	if err != nil {
		t.Fatalf("start TLS broker: %v", err)
	}
	t.Cleanup(cluster.Close)

	brokerAddr := cluster.ListenAddrs()[0]
	for _, tc := range []struct {
		name, wantError string
	}{
		{"pinned", ""},
		{"legacy without a pin", ""},
		{"mismatched pin", "fingerprint mismatch"},
		{"malformed pin", "invalid SSH host fingerprint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := startTransportTestSSH(t, brokerAddr)
			conn := map[string]any{
				"bootstrap_servers": brokerAddr,
				"tls":               "enable",
				"tls_ca_file":       caFile,
				"skipTLSVerify":     "false",
				"use_ssh":           "enable",
				"ssh_host":          "127.0.0.1",
				"ssh_port":          float64(server.port),
				"ssh_user":          "test",
				"ssh_password":      "test",
			}
			switch tc.name {
			case "pinned":
				conn["ssh_host_fingerprint"] = server.fingerprint
			case "mismatched pin":
				conn["ssh_host_fingerprint"] = ssh.FingerprintSHA256(newSSHHostKeyForPinTest(t))
			case "malformed pin":
				conn["ssh_host_fingerprint"] = "SHA256:invalid"
			}
			res := NewKafkaService().SetConnect("tls-over-ssh", conn, true)
			if tc.wantError != "" {
				if !strings.Contains(res.Err, tc.wantError) {
					t.Fatalf("SetConnect error = %q, want %q", res.Err, tc.wantError)
				}
				if server.authenticated.Load() || server.forwarded.Load() {
					t.Fatal("SSH client authenticated or opened a forward despite the rejected pin")
				}
				return
			}
			if res.Err != "" {
				t.Fatalf("SetConnect with verified TLS over SSH: %s", res.Err)
			}
			if !server.authenticated.Load() || !server.forwarded.Load() {
				t.Fatal("SetConnect succeeded without authenticating and forwarding through SSH")
			}
		})
	}
}

func transportTestTLS(t *testing.T) (*tls.Config, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// Trust this self-signed broker certificate explicitly. Match kfake's
	// advertised IP so the client can verify the broker identity over SSH.
	now := time.Now()
	cert := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	caFile := filepath.Join(t.TempDir(), "broker.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, caFile
}

type transportTestSSH struct {
	port                     int
	fingerprint              string
	authenticated, forwarded atomic.Bool
}

func startTransportTestSSH(t *testing.T, brokerAddr string) *transportTestSSH {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	fixture := &transportTestSSH{fingerprint: ssh.FingerprintSHA256(signer.PublicKey())}
	config := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, _ []byte) (*ssh.Permissions, error) {
			fixture.authenticated.Store(true)
			return nil, nil // Loopback-only test fixture.
		},
	}
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for test SSH client: %v", err)
	}
	fixture.port = listener.Addr().(*net.TCPAddr).Port
	ctx := t.Context()
	done := make(chan struct{})
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	go func() {
		defer close(done)
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		defer raw.Close()
		stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
		defer stop()
		deadline := time.Now().Add(10 * time.Second)
		_ = raw.SetDeadline(deadline)

		server, channels, requests, err := ssh.NewServerConn(raw, config)
		if err != nil {
			t.Logf("test SSH handshake: %v", err)
			return
		}
		defer server.Close()
		go ssh.DiscardRequests(requests)

		var forwards sync.WaitGroup
		for ch := range channels {
			forwards.Go(func() { forwardTransportTestChannel(ch, brokerAddr, deadline, &fixture.forwarded) })
		}
		forwards.Wait()
	}()
	return fixture
}

func forwardTransportTestChannel(open ssh.NewChannel, brokerAddr string, deadline time.Time, forwarded *atomic.Bool) {
	var dest struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if open.ChannelType() != "direct-tcpip" || ssh.Unmarshal(open.ExtraData(), &dest) != nil ||
		net.JoinHostPort(dest.Host, strconv.FormatUint(uint64(dest.Port), 10)) != brokerAddr {
		_ = open.Reject(ssh.Prohibited, "only the test broker may be forwarded")
		return
	}

	broker, err := (&net.Dialer{Deadline: deadline}).Dial("tcp4", brokerAddr)
	if err != nil {
		_ = open.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	defer broker.Close()
	_ = broker.SetDeadline(deadline)
	channel, requests, err := open.Accept()
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	forwarded.Store(true)

	// Stop both copies when either direction ends.
	toBrokerDone := make(chan struct{})
	go func() {
		defer close(toBrokerDone)
		_, _ = io.Copy(broker, channel)
		_ = broker.Close()
	}()
	_, _ = io.Copy(channel, broker)
	_ = channel.Close()
	_ = broker.Close()
	<-toBrokerDone
}
