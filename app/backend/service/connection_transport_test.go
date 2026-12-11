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
	sshPort, forwarded := startTransportTestSSH(t, brokerAddr)
	res := NewKafkaService().SetConnect("tls-over-ssh", map[string]any{
		"bootstrap_servers": brokerAddr,
		"tls":               "enable",
		"tls_ca_file":       caFile,
		"skipTLSVerify":     "false",
		"use_ssh":           "enable",
		"ssh_host":          "127.0.0.1",
		"ssh_port":          float64(sshPort),
		"ssh_user":          "test",
		"ssh_password":      "test",
	}, true)
	if res.Err != "" {
		t.Fatalf("SetConnect with verified TLS over SSH: %s", res.Err)
	}
	if !forwarded.Load() {
		t.Fatal("SetConnect succeeded without forwarding through SSH")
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

func startTransportTestSSH(t *testing.T, brokerAddr string) (int, *atomic.Bool) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true} // Local fixture, not a general SSH server.
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for test SSH client: %v", err)
	}
	ctx := t.Context()
	var forwarded atomic.Bool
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
			forwards.Go(func() { forwardTransportTestChannel(ch, brokerAddr, deadline, &forwarded) })
		}
		forwards.Wait()
	}()
	return listener.Addr().(*net.TCPAddr).Port, &forwarded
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
