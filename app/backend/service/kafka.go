/*
 * Copyright 2025 Bronya0 <tangssst@163.com>.
 * Author Github: https://github.com/Bronya0
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package service

import (
	"app/backend/common"
	"app/backend/types"
	"app/backend/utils/compress"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-resty/resty/v2"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/sasl/aws"
	"github.com/twmb/franz-go/pkg/sasl/oauth"
	"github.com/twmb/franz-go/pkg/sr"
	"golang.org/x/crypto/ssh"

	"github.com/jcmturner/gokrb5/v8/client"
	krbConfig "github.com/jcmturner/gokrb5/v8/config"
	"github.com/jcmturner/gokrb5/v8/keytab"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/kerberos"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"
)

type TopicConfig struct {
	Name              string
	NumPartitions     int32
	ReplicationFactor int16
}

type Service struct {
	connectName      string
	bootstrapServers []string
	config           []kgo.Opt
	kac              *kadm.Client
	client           *kgo.Client
	oneShot          *oneShotCache // 单次消费的 client 缓存（与流式消费完全隔离）
	oneShotMu        sync.Mutex    // 串行化单次消费：kgo 禁止对同一 client 并发 PollRecords
	mutex            sync.Mutex
	topics           []any
	topicsVersion    uint64 // 每次失效递增，防止正在查询的旧数据回填缓存
	groups           []any
	sshTunnel        *sshTunnel // 新增：存储 SSH 隧道
	streams          map[string]*StreamInstance
	// Streaming
	appCtx    context.Context   // Wails 运行时 context，用于 EventsEmit
	eventHook func(string, any) // 测试在启动流之前设置，用于接收事件

	// Schema Registry
	srAttempt *srConnectAttempt // protected by srMu
	srMu      sync.Mutex
	srClient  *sr.Client
	srCodecs  map[int]string // schemaID -> schema 全文缓存
	srURL     string
}

// StreamState 兼容保留的结构体（旧版单流状态）
type StreamState struct {
	Running bool   `json:"running"`
	Topic   string `json:"topic"`
	Group   string `json:"group"`
}

// oneShotCache 缓存单次消费的 client，避免每次消费都重新加入消费组。
// key 包含全部会影响 client 配置的参数，任一变化即重建。
type oneShotCache struct {
	key     string
	client  *kgo.Client
	pending []*kgo.Record // unread records from the last poll; guarded by oneShotMu
}

func (k *Service) ptr(s string) *string {
	return &s
}

// mapStr 从 map[string]any 中安全读取字符串（Wails 传参 key 可能缺失或类型不符）
func mapStr(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func NewKafkaService() *Service {
	return &Service{
		streams: map[string]*StreamInstance{},
	}
}

func (k *Service) Start(ctx context.Context) {
	k.appCtx = ctx
}

func (k *Service) Close(_ context.Context) bool {
	k.mutex.Lock()
	defer k.mutex.Unlock()

	if k.client != nil {
		k.client.Close()
	}
	if k.kac != nil {
		k.kac.Close()
	}
	if k.oneShot != nil && k.oneShot.client != nil {
		k.oneShot.client.Close()
		k.oneShot = nil
	}
	k.stopStreamsLocked("")
	if k.sshTunnel != nil {
		_ = k.sshTunnel.client.Close()
		k.sshTunnel = nil
	}
	k.client, k.kac, k.config = nil, nil, nil
	k.connectName, k.bootstrapServers = "", nil
	k.clearCacheLocked()
	k.ClearSchemaRegistry()
	fmt.Println("连接已关闭")
	return false
}

// SSH 隧道配置
type sshTunnel struct {
	client *ssh.Client
}

const brokerDialTimeout = 10 * time.Second

// dialBroker uses the SSH channel as the transport. If TLS is enabled, broker
// certificate verification still uses the broker address, not the SSH host.
func (t *sshTunnel) dialBroker(tlsConfig *tls.Config) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, brokerDialTimeout)
		defer cancel()
		conn, err := t.client.DialContext(ctx, network, addr)
		if err != nil || tlsConfig == nil {
			return conn, err
		}
		cfg := tlsConfig.Clone()
		if cfg.ServerName == "" {
			cfg.ServerName, _, err = net.SplitHostPort(addr)
			if err != nil {
				_ = conn.Close()
				return nil, err
			}
		}
		secured := tls.Client(conn, cfg)
		if err := secured.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, err
		}
		return secured, nil
	}
}

// setupSSHTunnel 建立 SSH 隧道
// 为所有 Kafka broker（包括通过元数据发现的 broker）建立可复用的 SSH 传输。
func (k *Service) setupSSHTunnel(conn map[string]any) (*sshTunnel, error) {
	useSSH, ok := conn["use_ssh"].(string)
	if !ok || useSSH != "enable" {
		return nil, nil // SSH 未启用，正常返回 nil
	}

	sshHost, ok := conn["ssh_host"].(string)
	if !ok || sshHost == "" {
		return nil, errors.New("SSH host is required")
	}
	sshPortF, ok := conn["ssh_port"].(float64)
	if !ok {
		sshPortF = 22
	}
	if sshPortF < 1 || sshPortF > 65535 || math.Trunc(sshPortF) != sshPortF {
		return nil, errors.New("SSH port must be an integer between 1 and 65535")
	}
	sshPort := int(sshPortF)

	sshUser, ok := conn["ssh_user"].(string)
	if !ok || sshUser == "" {
		return nil, errors.New("SSH user is required")
	}

	hostKeyCallback, err := sshHostKeyCallback(conn)
	if err != nil {
		return nil, err
	}

	// SSH 认证配置
	var authMethods []ssh.AuthMethod
	if sshPassword, ok := conn["ssh_password"].(string); ok && sshPassword != "" {
		authMethods = append(authMethods, ssh.Password(sshPassword))
	}
	if sshKeyFile, ok := conn["ssh_key_file"].(string); ok && sshKeyFile != "" {
		key, err := os.ReadFile(sshKeyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read SSH key file: %v", err)
		}
		signer, err := ssh.ParsePrivateKey(key)
		if err != nil {
			return nil, fmt.Errorf("failed to parse SSH key: %v", err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	}
	if len(authMethods) == 0 {
		return nil, errors.New("SSH authentication method is required (password or key)")
	}

	// SSH 客户端配置
	sshConfig := &ssh.ClientConfig{
		User:            sshUser,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
	}

	addr := net.JoinHostPort(sshHost, fmt.Sprint(sshPort))
	// ssh.Dial's Timeout only bounds TCP connect, not the SSH handshake.
	deadline := time.Now().Add(brokerDialTimeout)
	dialer := net.Dialer{Deadline: deadline}
	raw, err := dialer.Dial("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to dial SSH server: %w", err)
	}
	if err := raw.SetDeadline(deadline); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("set SSH handshake deadline: %w", err)
	}
	sshConn, channels, requests, err := ssh.NewClientConn(raw, addr, sshConfig)
	if err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("SSH handshake failed: %w", err)
	}
	if err := raw.SetDeadline(time.Time{}); err != nil {
		_ = sshConn.Close()
		return nil, fmt.Errorf("clear SSH handshake deadline: %w", err)
	}
	return &sshTunnel{client: ssh.NewClient(sshConn, channels, requests)}, nil
}

func (k *Service) SetConnect(connectName string, conn map[string]any, isTest bool) *types.ResultResp {
	k.mutex.Lock()
	defer k.mutex.Unlock()
	result := &types.ResultResp{}

	var config []kgo.Opt
	var brokerTLS *tls.Config

	connCopy := make(map[string]any)
	for k, v := range conn {
		connCopy[k] = v
	}

	// TLS配置
	if connCopy["tls"] == "enable" {
		brokerTLS = &tls.Config{
			InsecureSkipVerify: connCopy["skipTLSVerify"] == "true", // 开发环境可以设置为true
		}
		certFile, keyFile := mapStr(connCopy, "tls_cert_file"), mapStr(connCopy, "tls_key_file")
		if (certFile == "") != (keyFile == "") {
			result.Err = "TLS client certificate and key must both be provided"
			return result
		}
		if certFile != "" {
			cert, err := tls.LoadX509KeyPair(certFile, keyFile)
			if err != nil {
				result.Err = fmt.Sprintf("loading x509 key pair failed: %v", err)
				return result
			}
			brokerTLS.Certificates = []tls.Certificate{cert}
		}
		if caFile := mapStr(connCopy, "tls_ca_file"); caFile != "" {
			caCert, err := os.ReadFile(caFile)
			if err != nil {
				result.Err = fmt.Sprintf("reading CA file failed: %v", err)
				return result
			}
			caCertPool := x509.NewCertPool()
			if !caCertPool.AppendCertsFromPEM(caCert) {
				result.Err = "TLS CA file contains no valid PEM certificates"
				return result
			}
			brokerTLS.RootCAs = caCertPool
		}
	}
	// SASL配置
	if connCopy["sasl"] == "enable" {
		user := mapStr(connCopy, "sasl_user")
		pwd := mapStr(connCopy, "sasl_pwd")
		mechanism := mapStr(connCopy, "sasl_mechanism")
		switch strings.ToUpper(mechanism) {
		case "PLAIN":
			config = append(config, kgo.SASL(plain.Auth{User: user, Pass: pwd}.AsMechanism()))
		case "SCRAM-SHA-256":
			config = append(config, kgo.SASL(scram.Auth{User: user, Pass: pwd}.AsSha256Mechanism()))
		case "SCRAM-SHA-512":
			config = append(config, kgo.SASL(scram.Auth{User: user, Pass: pwd}.AsSha512Mechanism()))
		case "OAUTHBEARER":
			// 静态令牌模式：token 填在 SASL 密码框中
			token := pwd
			if token == "" {
				token = mapStr(connCopy, "oauth_token")
			}
			if token == "" {
				result.Err = "OAUTHBEARER token is required (fill it in the SASL password field)"
				return result
			}
			config = append(config, kgo.SASL(oauth.Auth{Token: token}.AsMechanism()))
		case "AWS_MSK_IAM":
			// AccessKey 填 SASL 用户名，SecretKey 填 SASL 密码；MSK IAM 要求 TLS
			if user == "" || pwd == "" {
				result.Err = "AWS MSK IAM requires access key and secret key"
				return result
			}
			if connCopy["tls"] != "enable" {
				result.Err = "AWS MSK IAM requires TLS to be enabled"
				return result
			}
			config = append(config, kgo.SASL(aws.Auth{
				AccessKey:    user,
				SecretKey:    pwd,
				SessionToken: mapStr(connCopy, "sasl_session_token"),
			}.AsManagedStreamingIAMMechanism()))
		case "GSSAPI":
			kt, err := keytab.Load(mapStr(connCopy, "kerberos_user_keytab"))
			if err != nil {
				result.Err = err.Error()
				return result
			}
			cfg, err := krbConfig.Load(mapStr(connCopy, "kerberos_krb5_conf"))
			if err != nil {
				result.Err = err.Error()
				return result
			}
			kerberosClient := client.NewWithKeytab(
				mapStr(connCopy, "Kerberos_user"),  // username (principal的第一部分)
				mapStr(connCopy, "Kerberos_realm"), // realm (Kerberos领域，大写的域名)
				kt,                                 // keytab对象
				cfg,                                // krb5配置对象
				client.DisablePAFXFAST(true),       // 禁用PA-FX-FAST，提高兼容性
			)
			// 创建GSSAPI认证
			config = append(config,
				kgo.SASL(kerberos.Auth{
					Client:           kerberosClient,
					Service:          mapStr(connCopy, "kerberos_service_name"),
					PersistAfterAuth: true,
				}.AsMechanism()))
		default:
			result.Err = fmt.Sprintf("unsupported SASL mechanism: %s", mechanism)
			return result
		}
	}
	bootstrapServersStr, ok := connCopy["bootstrap_servers"].(string)
	if !ok || bootstrapServersStr == "" {
		result.Err = "bootstrap_servers is required"
		return result
	}
	bootstrapServers := strings.Split(bootstrapServersStr, ",")

	config = append(
		config,
		kgo.SeedBrokers(bootstrapServers...),
		kgo.RecordPartitioner(newAutoPartitioner()),
		// 发送页的压缩选项只作用于消息体，不额外启用 franz-go 默认的 Snappy 批次压缩（#117）。
		kgo.ProducerBatchCompression(kgo.NoCompression()),
	)

	tunnel, err := k.setupSSHTunnel(connCopy)
	if err != nil {
		result.Err = fmt.Sprintf("SSH tunnel setup failed: %v", err)
		return result
	}
	defer func() {
		if tunnel != nil {
			_ = tunnel.client.Close()
		}
	}()
	if tunnel != nil {
		// franz-go does not allow DialTLSConfig and Dialer together.
		config = append(config, kgo.Dialer(tunnel.dialBroker(brokerTLS)))
	} else if brokerTLS != nil {
		config = append(config, kgo.DialTLSConfig(brokerTLS))
	}

	cl, err := kgo.NewClient(config...)
	if err != nil {
		result.Err = "NewClient Error：" + err.Error()
		return result
	}

	admin := kadm.NewClient(cl)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	topics, err := listTopicRows(ctx, cl)
	if err != nil {
		log.Println("连接集群失败", err)
		result.Err = "ListTopics Error：" + err.Error()
		admin.Close()
		return result
	}

	if !isTest {
		// 正式切换：先关闭所有旧资源（当前持有 mutex）
		k.stopStreamsLocked("")
		if k.client != nil {
			k.client.Close()
		}
		if k.kac != nil {
			k.kac.Close()
		}
		if k.oneShot != nil && k.oneShot.client != nil {
			k.oneShot.client.Close()
			k.oneShot = nil
		}
		if k.sshTunnel != nil {
			_ = k.sshTunnel.client.Close()
		}

		// 分配新资源
		k.connectName = connectName
		k.kac = admin
		k.client = cl
		k.config = config
		k.bootstrapServers = bootstrapServers
		k.sshTunnel = tunnel
		tunnel = nil // ownership moved to the active connection
		k.clearCacheLocked()
		k.topics = topics
	} else {
		// 测试连接：完成后关闭所有本次创建的资源
		admin.Close()
	}

	return result
}

// TestClient 测试连接
func (k *Service) TestClient(connectName string, conn map[string]any) *types.ResultResp {
	return k.SetConnect(connectName, conn, true)
}

// clients 在锁内快照当前的 admin/client 指针，避免与 SetConnect/Close 换端竞争。
// 快照后即使旧 client 被 Close，franz-go 也只返回错误，不会 panic。
func (k *Service) clients() (*kadm.Client, *kgo.Client) {
	k.mutex.Lock()
	defer k.mutex.Unlock()
	return k.kac, k.client
}

// adminClient 在锁内快照 admin 客户端指针。
func (k *Service) adminClient() *kadm.Client {
	kac, _ := k.clients()
	return kac
}

// clearCache 仅清空发起操作的连接的缓存（调用方不持锁）。
func (k *Service) clearCache(kac *kadm.Client) {
	k.mutex.Lock()
	defer k.mutex.Unlock()
	if k.kac == kac {
		k.clearCacheLocked()
	}
}

// clearCacheLocked 清空缓存，要求调用方已持有 k.mutex。
func (k *Service) clearCacheLocked() {
	k.topics = nil
	k.topicsVersion++
	k.groups = nil
}

// GetBrokers 获取集群信息（含 Controller）
func (k *Service) GetBrokers() *types.ResultResp {
	result := &types.ResultResp{}
	kac, client := k.clients()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	brokers, err := kac.ListBrokers(ctx)
	if err != nil {
		result.Err = "ListBrokers Error：" + err.Error()
		return result
	}

	// 通过 Metadata 请求获取 controller（KRaft 模式下同样是 controller quorum leader）
	controllerID := int32(-1)
	if client != nil {
		mreq := kmsg.NewPtrMetadataRequest()
		if mres, err := client.Request(ctx, mreq); err == nil {
			if m, ok := mres.(*kmsg.MetadataResponse); ok {
				controllerID = m.ControllerID
			}
		}
	}

	brokersResp := make([]map[string]any, 0)
	for _, broker := range brokers {
		brokersResp = append(brokersResp, map[string]any{
			"node_id":       broker.NodeID,
			"host":          broker.Host,
			"port":          broker.Port,
			"rack":          broker.Rack,
			"is_controller": broker.NodeID == controllerID,
		})
	}
	clusterInfo := map[string]any{
		"brokers":       brokersResp,
		"controller_id": controllerID,
	}
	result.Result = clusterInfo
	return result
}

// GetBrokerConfig 获取Broker配置
func (k *Service) GetBrokerConfig(brokerID int32) *types.ResultsResp {
	result := &types.ResultsResp{Results: make([]any, 0)}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	ctx := context.Background()
	configs, err := kac.DescribeBrokerConfigs(ctx, brokerID)
	if err != nil {
		result.Err = fmt.Sprintf("DescribeBrokerConfigs Error：%s", err.Error())
		return result
	}
	if len(configs) == 0 {
		result.Err = "No configurations found for the given broker ID"
		return result
	}

	cfg := configs[0].Configs
	sort.Slice(cfg, func(i, j int) bool {
		return cfg[i].Key < cfg[j].Key
	})

	for _, config := range cfg {
		result.Results = append(result.Results, map[string]any{
			"Name":      config.Key,
			"Value":     config.Value,
			"Source":    config.Source.String(),
			"Sensitive": config.Sensitive,
		})
	}
	return result
}

func listTopicRows(ctx context.Context, client *kgo.Client) ([]any, error) {
	// kadm.ListTopics 还会读 franz-go 的元数据缓存，写入后可能立即取到旧数据。
	metadata, err := kmsg.NewPtrMetadataRequest().RequestWith(ctx, client)
	if err != nil {
		return nil, err
	}
	topics := make([]kmsg.MetadataResponseTopic, 0, len(metadata.Topics))
	for _, topic := range metadata.Topics {
		switch err := kerr.ErrorForCode(topic.ErrorCode); err {
		case kerr.TopicAuthorizationFailed, kerr.ClusterAuthorizationFailed:
			return nil, err
		}
		if topic.Topic != nil && !topic.IsInternal {
			topics = append(topics, topic)
		}
	}
	sort.Slice(topics, func(i, j int) bool { return *topics[i].Topic < *topics[j].Topic })

	result := make([]any, 0, len(topics))
	for _, topic := range topics {
		partitionErrs := ""
		replicationFactor := 0
		var partitions []any
		for _, partition := range topic.Partitions {
			errMsg := ""
			if err := kerr.ErrorForCode(partition.ErrorCode); err != nil {
				errMsg = err.Error()
				partitionErrs += fmt.Sprintf("partition %d: %s\n", partition.Partition, errMsg)
			}
			if partition.Partition == 0 {
				replicationFactor = len(partition.Replicas)
			}
			partitions = append(partitions, map[string]any{
				"partition":       partition.Partition,
				"leader":          partition.Leader,
				"replicas":        partition.Replicas,
				"isr":             partition.ISR,
				"err":             errMsg,
				"LeaderEpoch":     partition.LeaderEpoch,
				"OfflineReplicas": partition.OfflineReplicas,
			})
		}
		if err := kerr.ErrorForCode(topic.ErrorCode); err != nil {
			partitionErrs = err.Error() + "\n" + partitionErrs
		}
		result = append(result, map[string]any{
			"ID":                 kadm.TopicID(topic.TopicID),
			"topic":              *topic.Topic,
			"partition_count":    len(topic.Partitions),
			"replication_factor": replicationFactor,
			"IsInternal":         topic.IsInternal,
			"Err":                partitionErrs,
			"partitions":         partitions,
		})
	}
	return result, nil
}

// GetTopics 获取主题信息
func (k *Service) GetTopics(noCache bool) *types.ResultsResp {
	result := &types.ResultsResp{Results: make([]any, 0)}
	k.mutex.Lock()
	client, cached, version := k.client, k.topics, k.topicsVersion
	k.mutex.Unlock()
	if client == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	if !noCache && len(cached) > 0 {
		result.Results = cached
		return result
	}

	topics, err := listTopicRows(context.Background(), client)
	if err != nil {
		result.Err = "ListTopics Error：" + err.Error()
		return result
	}

	k.mutex.Lock()
	defer k.mutex.Unlock()
	if k.client != client {
		result.Err = "Kafka connection changed; reload topics"
		return result
	}
	if k.topicsVersion == version {
		k.topics = topics
	}
	result.Results = topics
	return result
}

// GetTopicConfig 获取主题配置
func (k *Service) GetTopicConfig(topic string) *types.ResultsResp {
	result := &types.ResultsResp{Results: make([]any, 0)}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	res, err := kac.DescribeTopicConfigs(ctx, topic)
	if err != nil {
		result.Err = err.Error()
		return result
	}
	resource, err := res.On(topic, nil)
	if err != nil {
		result.Err = fmt.Sprintf("Config for %s: %v", topic, err)
		return result
	}
	if resource.Err != nil {
		result.Err = fmt.Sprintf("Config for %s: %v", topic, resource.Err)
		if resource.ErrMessage != "" {
			result.Err += " (" + resource.ErrMessage + ")"
		}
		return result
	}

	cfg := resource.Configs
	sort.Slice(cfg, func(i, j int) bool {
		return cfg[i].Key < cfg[j].Key
	})

	for _, config := range cfg {
		result.Results = append(result.Results, map[string]any{
			"Name":      config.Key,
			"Value":     config.Value,
			"Source":    config.Source.String(), // 使用 .String() 方法
			"Synonyms":  config.Synonyms,
			"Sensitive": config.Sensitive,
		})
	}
	return result
}

func (k *Service) GetTopicOffsets(topics []string, groupID string) *types.ResultResp {
	result := &types.ResultResp{}

	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	startOffsets, err := kac.ListStartOffsets(ctx, topics...)
	if err == nil {
		err = startOffsets.Error()
	}
	if err != nil {
		result.Err = "ListStartOffsets Error：" + err.Error()
		return result
	}

	endOffsets, err := kac.ListEndOffsets(ctx, topics...)
	if err == nil {
		err = endOffsets.Error()
	}
	if err != nil {
		result.Err = "ListEndOffsets Error：" + err.Error()
		return result
	}

	// An absent group has no commits; permission and broker errors are not absence.
	var committedOffsets kadm.OffsetResponses
	if groupID != "" {
		committedOffsets, err = kac.FetchOffsetsForTopics(ctx, groupID, topics...)
		if err != nil && !errors.Is(err, kerr.GroupIDNotFound) {
			result.Err = "FetchOffsetsForTopics Error：" + err.Error()
			return result
		}
	}

	// {"topicname":{"0":{"Topic":"1","Partition":0,"At":100,"LeaderEpoch":0,"Metadata":""},"1":。。。
	result.Result = map[string]any{
		"start_map":  k.ToMap(startOffsets.Offsets()),
		"end_map":    k.ToMap(endOffsets.Offsets()),
		"commit_map": k.ToMap(committedOffsets.Offsets()),
	}

	return result
}
func (k *Service) ToMap(mapStruct map[string]map[int32]kadm.Offset) map[string]map[int32]any {
	newMap := map[string]map[int32]any{}
	for k1, v := range mapStruct {
		if _, ok := newMap[k1]; !ok {
			newMap[k1] = make(map[int32]any)
		}
		for k2, v2 := range v {
			m := common.StructToMap(v2)
			newMap[k1][k2] = m
		}
	}
	return newMap
}

// GetGroups 获取消费组信息
func (k *Service) GetGroups() *types.ResultsResp {
	result := &types.ResultsResp{Results: make([]any, 0)}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	ctx := context.Background()
	groups, err := kac.ListGroups(ctx)
	if err != nil {
		result.Err = "ListGroups Error：" + err.Error()
		return result
	}

	sortedGroups := groups.Sorted()
	for _, group := range sortedGroups {
		result.Results = append(result.Results, map[string]any{
			"Group":        group.Group,
			"State":        group.State,
			"ProtocolType": group.ProtocolType,
			"Coordinator":  group.Coordinator,
		})
	}
	k.mutex.Lock()
	k.groups = result.Results
	k.mutex.Unlock()
	return result
}

// GetGroupMembers 获取消费组下的成员信息
func (k *Service) GetGroupMembers(groupLst []string) *types.ResultsResp {
	result := &types.ResultsResp{Results: make([]any, 0)}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	ctx := context.Background()
	groups, err := kac.DescribeGroups(ctx, groupLst...)
	if err != nil {
		result.Err = "DescribeGroups Error：" + err.Error()
		return result
	}

	sortedGroups := groups.Sorted()
	for _, describedGroup := range sortedGroups {
		if describedGroup.Err != nil {
			// 单个 group 出错不阻塞其余 group 的展示
			log.Printf("describe group %s failed: %v", describedGroup.Group, describedGroup.Err)
			continue
		}
		membersLst := make([]any, 0)
		for _, member := range describedGroup.Members {
			subscribedTPs := make(map[string][]int32)
			// member.Assigned.AsConsumer(): 解析的是 "SyncGroup" 请求中的元数据。
			// 何时使用: 在 JoinGroup 阶段之后，消费者组的 Leader 会根据所有成员的订阅信息和分配策略，为每个成员分配具体的分区。然后，Leader 会通过 SyncGroup 请求将这个分配结果告诉 Broker，Broker 再将结果分发给各个成员。
			// 包含什么内容: 这部分元数据包含了最终的分区分配结果。也就是说，你能明确地知道这个消费者成员被分配到了哪些主题的哪些具体分区 (partitions)。
			// 关键点: 这是实际生效的分配方案。如果你想知道一个消费者当前正在处理哪些分区，应该查看这里的数据。
			if consumerMetadata, ok := member.Assigned.AsConsumer(); ok {
				tps := consumerMetadata.Topics
				for _, tp := range tps {
					subscribedTPs[tp.Topic] = tp.Partitions
				}
			}
			membersLst = append(membersLst, map[string]any{
				"MemberID":   member.MemberID,
				"InstanceID": member.InstanceID,
				"ClientID":   member.ClientID,
				"ClientHost": member.ClientHost,
				"TPs":        subscribedTPs, // TPs:map[topicName:[0]]]]
			})
		}
		result.Results = append(result.Results, map[string]any{
			"Group":        describedGroup.Group,
			"Coordinator":  describedGroup.Coordinator.Host,
			"State":        describedGroup.State,
			"ProtocolType": describedGroup.ProtocolType,
			"Protocol":     describedGroup.Protocol,
			"Members":      membersLst,
		})
	}
	return result
}

// CreateTopics 创建主题
func (k *Service) CreateTopics(topics []string, numPartitions, replicationFactor int, configs map[string]string) *types.ResultResp {
	result := &types.ResultResp{}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}

	// 操作可能部分成功（或响应丢失），无论是否报错都在返回前失效缓存。
	defer k.clearCache(kac)

	// 转换为 map[string]*string
	pointerMap := make(map[string]*string)
	for key, value := range configs {
		pointerMap[key] = &value
	}

	ctx := context.Background()
	resp, err := kac.CreateTopics(ctx, int32(numPartitions), int16(replicationFactor), pointerMap, topics...)
	if err != nil {
		result.Err = "CreateTopics Error：" + err.Error()
		return result
	}
	err = resp.Error()
	if err != nil {
		result.Err = "CreateTopics Error：" + err.Error()
		return result
	}

	return result
}

// DeleteTopic 删除主题
func (k *Service) DeleteTopic(topics []string) *types.ResultResp {
	result := &types.ResultResp{}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}

	defer k.clearCache(kac)

	ctx := context.Background()
	for _, topic := range topics {
		resp, err := kac.DeleteTopic(ctx, topic)
		if err != nil {
			result.Err = "DeleteTopic Error：" + err.Error()
			return result
		}
		if resp.Err != nil {
			result.Err = "DeleteTopic Error：" + resp.Err.Error()
			return result
		}
	}
	return result
}

// DeleteGroup 删除Group
func (k *Service) DeleteGroup(group string) *types.ResultResp {
	result := &types.ResultResp{}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}

	k.clearCache(kac)

	ctx := context.Background()
	resp, err := kac.DeleteGroup(ctx, group)
	if err != nil {
		result.Err = "DeleteGroup Error：" + err.Error()
		return result
	}
	if resp.Err != nil {
		result.Err = "DeleteGroup Error：" + resp.Err.Error()
		return result
	}
	return result
}

// CreatePartitions 添加分区
func (k *Service) CreatePartitions(topics []string, count int) *types.ResultResp {
	result := &types.ResultResp{}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}

	defer k.clearCache(kac)

	ctx := context.Background()
	for _, topic := range topics {
		resp, err := kac.CreatePartitions(ctx, count, topic)
		if err != nil {
			result.Err = "CreatePartitions Error：" + err.Error()
			return result
		}
		err = resp.Error()
		if err != nil {
			result.Err = "CreatePartitions Error：" + err.Error()
			return result
		}
	}

	return result
}

// AlterTopicConfig 修改主题配置
func (k *Service) AlterTopicConfig(topic string, name, value string) *types.ResultsResp {
	result := &types.ResultsResp{Results: make([]any, 0)}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	ac := []kadm.AlterConfig{
		{
			Name:  name,
			Op:    kadm.SetConfig,
			Value: &value,
		},
	}

	ctx := context.Background()
	resp, err := kac.AlterTopicConfigs(ctx, ac, topic)
	if err != nil {
		result.Err = "AlterTopicConfigs Error：" + err.Error()
		return result
	}
	for _, v := range resp {
		if v.Err != nil {
			result.Err = "AlterTopicConfigs Error：" + v.Err.Error()
			return result
		}
	}
	return result
}

func (k *Service) AlterNodeConfig(nodeId int32, name, value string) *types.ResultsResp {
	result := &types.ResultsResp{Results: make([]any, 0)}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	ac := []kadm.AlterConfig{
		{
			Name:  name,
			Op:    kadm.SetConfig,
			Value: &value,
		},
	}

	ctx := context.Background()
	resp, err := kac.AlterBrokerConfigs(ctx, ac, nodeId)
	if err != nil {
		result.Err = "AlterBrokerConfigs Error：" + err.Error()
		return result
	}
	for _, v := range resp {
		if v.Err != nil {
			result.Err = "AlterBrokerConfigs Error：" + v.Err.Error()
			return result
		}
	}
	return result
}

// Produce 生产消息
func (k *Service) Produce(topic string, key, value string, partition, num int, headers []map[string]string, compressMethod string) *types.ResultsResp {
	result := &types.ResultsResp{Results: make([]any, 0)}
	_, client := k.clients()
	if client == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if topic == "" {
		result.Err = "topic is required"
		return result
	}
	if num < 1 {
		result.Err = "message count must be positive"
		return result
	}
	if partition > math.MaxInt32 {
		result.Err = "partition is out of range"
		return result
	}

	st := time.Now()
	headers2 := make([]kgo.RecordHeader, len(headers))
	for i := 0; i < len(headers); i++ {
		headers2[i] = kgo.RecordHeader{
			Key:   headers[i]["key"],
			Value: []byte(headers[i]["value"]),
		}
	}
	var data []byte
	var err error
	switch compressMethod {
	case "gzip":
		data, err = compress.Gzip([]byte(value))
	case "lz4":
		data, err = compress.Lz4([]byte(value))
	case "zstd":
		data, err = compress.Zstd([]byte(value))
	case "snappy":
		data, err = compress.Snappy([]byte(value))
	default:
		data = []byte(value)
	}
	if err != nil {
		result.Err = "Failed to compress data: " + err.Error()
		return result
	}
	var keyBytes []byte
	if key != "" {
		keyBytes = []byte(key)
	}
	record := kgo.Record{Topic: topic, Key: keyBytes, Value: data, Headers: headers2, Partition: -1}
	if partition >= 0 {
		record.Partition = int32(partition)
	}
	acknowledged, err := produceRepeated(ctx, client.ProduceSync, record, num)
	if err != nil {
		result.Err = fmt.Sprintf("Produce failed: Kafka acknowledged %d of %d messages: %v", acknowledged, num, err)
		return result
	}
	fmt.Printf("耗时：%.4f秒\n", time.Since(st).Seconds())
	return result
}

// ReproduceMessages 将消息回放到目标 topic。有 ReplayBytes 时保留原始 Key/Value，否则发送表格文本。
// 在发送任何一条消息前，先验证所有行。
func (k *Service) ReproduceMessages(targetTopic string, rows []any) *types.ResultResp {
	result := &types.ResultResp{}
	_, client := k.clients()
	if client == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	if targetTopic == "" {
		result.Err = "target topic is required"
		return result
	}
	if len(rows) == 0 {
		result.Err = "no messages to reproduce"
		return result
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	records := make([]*kgo.Record, 0, len(rows))
	for i, r := range rows {
		m, ok := r.(map[string]any)
		key, keyOK := m["Key"].(string)
		value, valueOK := m["Value"].(string)
		if !ok || !keyOK || !valueOK {
			result.Err = fmt.Sprintf("Invalid message at row %d: Key and Value must be strings", i+1)
			return result
		}
		rec := &kgo.Record{
			Topic:     targetTopic,
			Key:       []byte(key),
			Value:     []byte(value),
			Partition: -1,
		}
		if raw, exists := m[replayBytesField]; exists {
			if err := applyReplayBytes(rec, raw); err != nil {
				result.Err = fmt.Sprintf("Invalid replay bytes at row %d: %v", i+1, err)
				return result
			}
		}
		if raw, exists := m["Headers"]; exists {
			hs, ok := raw.(string)
			if !ok {
				result.Err = fmt.Sprintf("Invalid message at row %d: Headers must be a string", i+1)
				return result
			}
			var err error
			rec.Headers, err = parseMessageHeaders(hs)
			if err != nil {
				result.Err = fmt.Sprintf("Invalid headers at row %d: %v", i+1, err)
				return result
			}
		}
		records = append(records, rec)
	}
	res := client.ProduceSync(ctx, records...)
	if err := res.FirstErr(); err != nil {
		result.Err = "Reproduce Error：" + err.Error()
		return result
	}
	result.Result = map[string]any{"count": len(records)}
	return result
}

const replayBytesField = "ReplayBytes"

// Keep original bytes only when the displayed text cannot represent them.
// Each override is either a base64 string or null (a Kafka null, not empty bytes).
func addReplayBytes(row map[string]any, record *kgo.Record, key, value string) {
	var raw map[string]any
	for _, field := range [...]struct {
		name, text string
		data       []byte
	}{{"Key", key, record.Key}, {"Value", value, record.Value}} {
		if field.data != nil && string(field.data) == field.text && utf8.Valid(field.data) {
			continue
		}
		if raw == nil {
			raw = make(map[string]any, 2)
		}
		if field.data == nil {
			raw[field.name] = nil
		} else {
			raw[field.name] = base64.StdEncoding.EncodeToString(field.data)
		}
	}
	if raw != nil {
		row[replayBytesField] = raw
	}
}

func applyReplayBytes(record *kgo.Record, metadata any) error {
	raw, ok := metadata.(map[string]any)
	if !ok || raw == nil {
		return errors.New("ReplayBytes must be an object")
	}
	for field, value := range raw {
		var dest *[]byte
		switch field {
		case "Key":
			dest = &record.Key
		case "Value":
			dest = &record.Value
		default:
			return fmt.Errorf("unexpected field %q", field)
		}
		if value == nil {
			*dest = nil
			continue
		}
		encoded, ok := value.(string)
		if !ok {
			return fmt.Errorf("%s must be a base64 string or null", field)
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		*dest = data
	}
	return nil
}

// Consumer 消费消息（单次拉取）。
// startOffset >= 0 时从该 offset 开始，覆盖首次分配时的提交位置；-1 表示未指定。
// 说明：client 缓存的 key 包含全部影响行为的参数；相同 key 复用 client 可以继续上次的进度，
// 与流式消费的 client 完全隔离，避免并发 PollRecords。
func (k *Service) Consumer(topic string, group string, num, timeout int, decompress string, isolationLevel string, isCommit, isLatest bool, startTimestamp int, startOffset int64, decode string) *types.ResultsResp {
	result := &types.ResultsResp{Results: make([]any, 0)}
	_, connectedClient := k.clients()
	if connectedClient == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	st := time.Now()
	if num <= 0 || timeout <= 0 || time.Duration(timeout) > math.MaxInt64/time.Second {
		result.Err = "message count and a valid poll timeout are required"
		return result
	}
	if topic == "" {
		result.Err = "topic is required"
		return result
	}
	group = normalizeConsumerGroup(group)

	// 缓存 key：任何影响 client 配置的参数都参与
	resetKey := fmt.Sprintf("%d|%d|%d", startTimestamp, bool2int(isLatest), startOffset)
	cacheKey := strings.Join([]string{group, topic, strings.ToLower(isolationLevel), resetKey}, "\x00")

	// 串行化单次消费：kgo 禁止对同一 client 并发 PollRecords，
	// 且缓存 key 变化时会 Close 旧 client，不能与进行中的 poll 并发
	k.oneShotMu.Lock()
	defer k.oneShotMu.Unlock()

	cache, err := k.oneShotFor(connectedClient, cacheKey, topic, group, isolationLevel, isLatest, startTimestamp, startOffset)
	if err != nil {
		result.Err = "Consumer Error：" + err.Error()
		return result
	}
	cl := cache.client
	records := cache.pending
	if len(records) == 0 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
		defer cancel()
		fetches := cl.PollRecords(ctx, num)
		records = fetches.Records()

		if fetches.IsClientClosed() {
			k.discardOneShot(cl)
			result.Err = "Client Closed, Please Retry"
			return result
		}
		if len(records) == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			result.Err = "Consume Timeout, Maybe No Message"
			return result
		}
		var errStrs []string
		for _, e := range fetches.Errors() {
			if !errors.Is(e.Err, context.DeadlineExceeded) && !errors.Is(e.Err, context.Canceled) {
				errStrs = append(errStrs, e.Err.Error())
			}
		}
		if len(errStrs) > 0 {
			k.discardOneShot(cl)
			result.Err = strings.Join(errStrs, "; ")
			return result
		}
	}

	count := min(num, len(records))
	res := make([]any, 0, count)
	for i, v := range records[:count] {
		if v == nil {
			continue
		}
		row, err := k.buildMessageRow(v, decompress, decode)
		if err != nil {
			// Retain the undelivered poll. Recreating a "latest" reader (or a
			// group without commits) could miss these records on retry.
			cache.pending = records
			result.Err = fmt.Sprintf("Failed to decode %s-%d at offset %d: %v", v.Topic, v.Partition, v.Offset, err)
			return result
		}
		row["ID"] = i
		res = append(res, row)
	}
	clear(records[:count])
	cache.pending = records[count:]
	if len(cache.pending) == 0 {
		cache.pending = nil
	}
	result.Results = res

	fmt.Printf("耗时：%.4f秒\n", time.Since(st).Seconds())
	fmt.Println(topic, group, num)

	// PollRecords tracked offsets for the entire batch. If the user lowered
	// the retry count, commit only when every record from that poll was delivered.
	if isCommit && group != "" && len(cache.pending) == 0 {
		log.Println("提交offset...")
		// 带超时提交，避免 broker 不可达时无限重试导致 Wails 调用挂死
		commitCtx, commitCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer commitCancel()
		if err := cl.CommitUncommittedOffsets(commitCtx); err != nil {
			k.discardOneShot(cl)
			result.Err = "Failed to submit offsets: " + err.Error()
			return result
		}
	}
	return result
}

func (k *Service) discardOneShot(cl *kgo.Client) {
	k.mutex.Lock()
	isCurrent := k.oneShot != nil && k.oneShot.client == cl
	if isCurrent {
		k.oneShot = nil
	}
	k.mutex.Unlock()
	if isCurrent {
		cl.Close()
	}
}

// oneShotFor 在排队等待 oneShotMu 后重新确认连接，避免旧请求误读或提交到新集群。
func (k *Service) oneShotFor(connectedClient *kgo.Client, cacheKey, topic, group, isolationLevel string, isLatest bool, startTimestamp int, startOffset int64) (*oneShotCache, error) {
	k.mutex.Lock()
	defer k.mutex.Unlock()
	if k.client == nil || k.client != connectedClient {
		return nil, errors.New("cluster connection changed; retry on the active connection")
	}
	if k.oneShot != nil && k.oneShot.key == cacheKey {
		return k.oneShot, nil
	}
	cl, err := k.newConsumerClient(topic, group, isolationLevel, isLatest, startTimestamp, startOffset)
	if err != nil {
		return nil, err
	}
	if k.oneShot != nil {
		k.oneShot.client.Close()
	}
	k.oneShot = &oneShotCache{key: cacheKey, client: cl}
	return k.oneShot, nil
}

func normalizeConsumerGroup(group string) string {
	if group == "__kafka_king_auto_generate__" {
		return "" // Compatibility with saved settings from before Direct Consume.
	}
	return group
}

// newConsumerClient 创建一个用于消费（单次或流式）的 kgo client。
// 与主 client（k.client）分离，关闭互不影响。
// group 为空时采用 Direct Consume 独立直连消费，不向 Kafka 注册消费组。
func (k *Service) newConsumerClient(topic string, group string, isolationLevel string, isLatest bool, startTimestamp int, startOffset int64) (*kgo.Client, error) {
	if startOffset < -1 {
		return nil, errors.New("start offset must be non-negative or -1 (unspecified)")
	}
	group = normalizeConsumerGroup(group)
	conf := append(k.config,
		kgo.ConsumeTopics(topic),
	)
	if strings.ToLower(isolationLevel) == "read_committed" {
		conf = append(conf, kgo.FetchIsolationLevel(kgo.ReadCommitted()))
	} else {
		conf = append(conf, kgo.FetchIsolationLevel(kgo.ReadUncommitted()))
	}
	if group != "" {
		conf = append(conf, kgo.ConsumerGroup(group), kgo.DisableAutoCommit())
	}

	switch {
	case startOffset >= 0:
		offset := kgo.NewOffset().At(startOffset)
		conf = append(conf, kgo.ConsumeResetOffset(offset))
		if group != "" {
			// Keep the explicit seek on the group's first assignment without
			// resetting already visited partitions after a rebalance.
			var seen sync.Map // partition -> struct{} (this consumer subscribes to one topic)
			conf = append(conf, kgo.AdjustFetchOffsetsFn(
				func(_ context.Context, offsets map[string]map[int32]kgo.Offset) (map[string]map[int32]kgo.Offset, error) {
					for part := range offsets[topic] {
						if _, already := seen.LoadOrStore(part, struct{}{}); !already {
							offsets[topic][part] = offset
						}
					}
					return offsets, nil
				},
			))
		}
	case startTimestamp != 0:
		conf = append(conf, kgo.ConsumeResetOffset(kgo.NewOffset().AfterMilli(int64(startTimestamp))))
	case isLatest:
		conf = append(conf, kgo.ConsumeResetOffset(kgo.NewOffset().AtEnd()))
	default:
		conf = append(conf, kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	}

	return kgo.NewClient(conf...)
}

func bool2int(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Keep the display format readable while preserving order, repeated names,
// null values and binary values (which JSON cannot represent as UTF-8 text).
type messageHeader struct {
	Key      *string `json:"key"`
	Value    *string `json:"value"`
	Encoding string  `json:"encoding,omitempty"`
}

func getHeadersString(headers []kgo.RecordHeader) string {
	if len(headers) == 0 {
		return ""
	}
	rows := make([]messageHeader, 0, len(headers))
	for _, h := range headers {
		row := messageHeader{Key: &h.Key}
		if h.Value != nil {
			value := string(h.Value)
			if !utf8.Valid(h.Value) {
				value = base64.StdEncoding.EncodeToString(h.Value)
				row.Encoding = "base64"
			}
			row.Value = &value
		}
		rows = append(rows, row)
	}
	data, _ := json.Marshal(rows) // only string fields; cannot fail
	return string(data)
}

func parseMessageHeaders(raw string) ([]kgo.RecordHeader, error) {
	data := bytes.TrimSpace([]byte(raw))
	if len(data) == 0 {
		return nil, nil
	}
	var rows []messageHeader
	switch data[0] {
	case '[':
		if err := json.Unmarshal(data, &rows); err != nil {
			return nil, err
		}
	case '{': // 兼容旧版的 JSON 对象格式（没有顺序或重名信息）
		var old map[string]*string
		if err := json.Unmarshal(data, &old); err != nil {
			return nil, err
		}
		for key, value := range old {
			rows = append(rows, messageHeader{Key: &key, Value: value})
		}
	default:
		return nil, errors.New("expected a JSON array or object")
	}
	headers := make([]kgo.RecordHeader, 0, len(rows))
	for _, row := range rows {
		if row.Key == nil {
			return nil, errors.New("missing header key")
		}
		h := kgo.RecordHeader{Key: *row.Key}
		switch {
		case row.Encoding == "":
			if row.Value != nil {
				h.Value = []byte(*row.Value)
			}
		case row.Encoding == "base64" && row.Value != nil:
			var err error
			h.Value, err = base64.StdEncoding.DecodeString(*row.Value)
			if err != nil {
				return nil, err
			}
		default:
			return nil, errors.New("invalid header encoding")
		}
		headers = append(headers, h)
	}
	return headers, nil
}

// GetAcls 获取 ACL 列表
// Kafka 在执行需要授权的操作（如描述 ACLs、创建主题、删除主题等）时，
// 会检查发出请求的客户端的身份（Principal），然后根据为该 Principal 配置的 ACL 规则来决定是否允许该操作。
// 如果你没有在 franz-go 客户端配置 SASL 或其他身份验证机制（如 TLS 客户端证书），broker 通常会将其视为 匿名用户 (Anonymous Principal)。
// 默认情况下，或者在安全配置得当的 Kafka 集群中，匿名用户通常没有执行敏感管理操作（包括描述所有 ACLs）的权限。描述所有 ACLs 需要对 Cluster 资源有 Describe 权限，这通常不会授予匿名用户。
func (k *Service) GetAcls() *types.ResultsResp {
	result := &types.ResultsResp{Results: make([]any, 0)}
	kac, client := k.clients()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// 使用原始请求查询全部 ACL（所有过滤维度均为 Any）。
	// 不用 kadm 的 builder：它无法表达“任意 principal/host”的全通配查询，
	// 构造不出任何 describe 请求时会静默返回空列表。
	req := kmsg.NewPtrDescribeACLsRequest()
	req.ResourceType = kmsg.ACLResourceTypeAny
	req.ResourcePatternType = kmsg.ACLResourcePatternTypeAny
	req.Operation = kmsg.ACLOperationAny
	req.PermissionType = kmsg.ACLPermissionTypeAny
	resp, err := client.Request(ctx, req)
	if err != nil {
		result.Err = fmt.Sprintf("Failed to list ACLs: %v", err)
		return result
	}
	mres, ok := resp.(*kmsg.DescribeACLsResponse)
	if !ok {
		result.Err = "unexpected DescribeACLs response type"
		return result
	}
	if code := kerr.ErrorForCode(mres.ErrorCode); code != nil {
		result.Err = fmt.Sprintf("Failed to list ACLs: %v", code)
		return result
	}
	for _, res := range mres.Resources {
		for _, acl := range res.ACLs {
			result.Results = append(result.Results, map[string]any{
				"principal":      acl.Principal,
				"host":           acl.Host,
				"operation":      acl.Operation.String(),
				"resourceType":   res.ResourceType.String(),
				"resourceName":   res.ResourceName,
				"patternType":    res.ResourcePatternType.String(),
				"permissionType": acl.PermissionType.String(),
			})
		}
	}
	return result
}

// parseAcl uses creation defaults only for new rules. A delete must identify
// exactly the rule displayed by GetAcls, including its host and pattern type.
func parseAcl(acl map[string]any, forDelete bool) (*kadm.ACLBuilder, error) {
	principal, _ := acl["principal"].(string)
	if principal == "" {
		return nil, errors.New("invalid or missing principal")
	}
	operation, _ := acl["operation"].(string)
	op, err := kmsg.ParseACLOperation(operation)
	if err != nil || op <= kmsg.ACLOperationAny {
		return nil, fmt.Errorf("a concrete ACL operation is required: %q", operation)
	}
	host, hostOK := acl["host"].(string)
	if _, exists := acl["host"]; exists && !hostOK {
		return nil, errors.New("host must be a string")
	}
	if host == "" {
		if forDelete {
			return nil, errors.New("host is required to delete an ACL")
		}
		host = "*"
	}
	patternName, patternOK := acl["patternType"].(string)
	if _, exists := acl["patternType"]; exists && !patternOK {
		return nil, errors.New("patternType must be a string")
	}
	if !forDelete && patternName == "" {
		patternName = "LITERAL"
	}
	pattern, err := kmsg.ParseACLResourcePatternType(patternName)
	if err != nil || (pattern != kmsg.ACLResourcePatternTypeLiteral && pattern != kmsg.ACLResourcePatternTypePrefixed) {
		return nil, fmt.Errorf("patternType must be LITERAL or PREFIXED: %q", patternName)
	}
	builder := kadm.NewACLs().Operations(op).ResourcePatternType(pattern)

	permission, _ := acl["permissionType"].(string)
	switch strings.ToUpper(permission) {
	case "ALLOW":
		builder.Allow(principal).AllowHosts(host)
	case "DENY":
		builder.Deny(principal).DenyHosts(host)
	default:
		return nil, fmt.Errorf("permissionType must be ALLOW or DENY: %q", permission)
	}

	resourceType, _ := acl["resourceType"].(string)
	resourceType = strings.ToUpper(resourceType)
	resourceName, nameOK := acl["resourceName"].(string)
	if _, exists := acl["resourceName"]; exists && !nameOK {
		return nil, errors.New("resourceName must be a string")
	}
	if resourceName == "" && (forDelete || resourceType != "CLUSTER") {
		return nil, errors.New("resourceName is required")
	}
	switch resourceType {
	case "TOPIC":
		builder.Topics(resourceName)
	case "GROUP":
		builder.Groups(resourceName)
	case "CLUSTER":
		if resourceName != "" && resourceName != "kafka-cluster" {
			return nil, errors.New("the CLUSTER resource name must be kafka-cluster")
		}
		builder.Clusters()
	case "TRANSACTIONAL_ID":
		builder.TransactionalIDs(resourceName)
	case "DELEGATION_TOKEN":
		builder.DelegationTokens(resourceName)
	default:
		return nil, fmt.Errorf("unsupported resourceType: %q", resourceType)
	}
	return builder, nil
}

func aclResultError(verb string, err error, detail string) string {
	message := fmt.Sprintf("Failed to %s ACL: %v", verb, err)
	if detail != "" {
		message += ": " + detail
	}
	return message
}

// CreateAcl 创建 ACL
func (k *Service) CreateAcl(acl map[string]any) *types.ResultResp {
	result := &types.ResultResp{}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	builder, err := parseAcl(acl, false)
	if err != nil {
		result.Err = "Failed to parse ACL: " + err.Error()
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	results, err := kac.CreateACLs(ctx, builder)
	if err != nil {
		result.Err = aclResultError("create", err, "")
		return result
	}
	for _, res := range results {
		if res.Err != nil {
			result.Err = aclResultError("create", res.Err, res.ErrMessage)
			return result
		}
	}
	return result
}

// DeleteAcl 删除 ACL
func (k *Service) DeleteAcl(acl map[string]any) *types.ResultResp {
	result := &types.ResultResp{}
	kac := k.adminClient()
	if kac == nil {
		result.Err = common.PleaseSelectErr
		return result
	}
	builder, err := parseAcl(acl, true)
	if err != nil {
		result.Err = "Failed to parse ACL: " + err.Error()
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	results, err := kac.DeleteACLs(ctx, builder)
	if err != nil {
		result.Err = aclResultError("delete", err, "")
		return result
	}
	for _, res := range results {
		if res.Err != nil {
			result.Err = aclResultError("delete", res.Err, res.ErrMessage)
			return result
		}
		for _, acl := range res.Deleted {
			if acl.Err != nil {
				result.Err = aclResultError("delete", acl.Err, acl.ErrMessage)
				return result
			}
		}
	}
	return result
}

// CheckAndSendAlert 检查积压并发送告警
func (k *Service) CheckAndSendAlert(alertReq types.AlertRequest, alertConfig types.AlertConfig) *types.ResultResp {
	result := &types.ResultResp{}

	if !alertConfig.Enabled {
		return result
	}

	if alertConfig.WebhookURL == "" {
		result.Err = "Webhook URL不能为空"
		return result
	}

	// 检查总积压是否超过阈值
	if alertReq.TotalLag < alertConfig.Threshold {
		fmt.Printf("总积压 %d 未超过阈值 %d", alertReq.TotalLag, alertConfig.Threshold)
		return result
	}

	// 准备告警消息
	fmt.Printf("准备告警消息: %s\n", alertConfig.MessageTemplate)
	alertMsg, err := prepareAlertMessage(alertReq, alertConfig.MessageTemplate)
	if err != nil {
		result.Err = fmt.Sprintf("准备告警消息失败: %v", err)
		return result
	}

	// 发送告警
	fmt.Printf("发送告警消息: %s\n", alertMsg)
	err = sendWebhookRequest(alertConfig.WebhookURL, alertConfig.CustomHeader, alertMsg)
	if err != nil {
		result.Err = fmt.Sprintf("发送告警失败: %v", err)
		return result
	}

	return result
}

// prepareAlertMessage 准备告警消息
func prepareAlertMessage(alertReq types.AlertRequest, template string) (string, error) {
	// 如果没有提供模板，使用默认模板
	if template == "" {
		template = `Kafka消费者组积压告警
消费者组: {{consumer_group}}
总积压: {{total_lag}}
阈值: {{threshold}}
告警时间: {{timestamp}}

Topic积压详情:
{{topics}}`
	}

	topicsLines := make([]string, 0, len(alertReq.TopicLags))
	for _, topic := range alertReq.TopicLags {
		topicsLines = append(topicsLines, fmt.Sprintf("  %s: %d", topic.TopicName, topic.Lag))
	}

	lag, threshold := fmt.Sprint(alertReq.TotalLag), fmt.Sprint(alertReq.Threshold)
	numeric := []string{
		"{{total_lag}}", lag, "[total_lag]", lag, "[lag]", lag,
		"{{threshold}}", threshold, "[threshold]", threshold,
	}
	// Recognize JSON independently of inserted text, allowing numeric
	// placeholders to appear either inside or outside JSON strings.
	isJSON := json.Valid([]byte(strings.NewReplacer(numeric...).Replace(template)))
	encodeText := func(value string) string {
		if !isJSON {
			return value
		}
		quoted, _ := json.Marshal(value) // A string always marshals successfully.
		return string(quoted[1 : len(quoted)-1])
	}
	group := encodeText(alertReq.ConsumerGroup)
	timestamp := encodeText(alertReq.Timestamp)
	topics := encodeText(strings.Join(topicsLines, "\n"))
	replacer := strings.NewReplacer(append(numeric,
		"{{consumer_group}}", group, "[consumer_group]", group, "[group]", group,
		"{{timestamp}}", timestamp, "[timestamp]", timestamp,
		"{{topics}}", topics, "[topics]", topics,
	)...)
	// Do not interpret placeholder-like text that came from Kafka as a template.
	return replacer.Replace(template), nil
}

// sendWebhookRequest 使用go-resty发送webhook请求
func sendWebhookRequest(url string, customHeader string, message string) error {
	// 创建resty客户端
	client := resty.New().
		SetTimeout(10*time.Second).
		SetHeader("Content-Type", "application/json")

	// 添加自定义头
	if customHeader != "" {
		parts := strings.SplitN(customHeader, ":", 2)
		if len(parts) == 2 {
			headerName := strings.TrimSpace(parts[0])
			headerValue := strings.TrimSpace(parts[1])
			client.SetHeader(headerName, headerValue)
		}
	}

	// 发送POST请求
	resp, err := client.R().
		SetBody(message).
		Post(url)

	if err != nil {
		return fmt.Errorf("发送请求失败: %v", err)
	}

	fmt.Printf("结果: %s\n", resp.Body())

	// 检查状态码
	if resp.StatusCode() < 200 || resp.StatusCode() >= 300 {
		return fmt.Errorf("HTTP错误: %d", resp.StatusCode())
	}

	return nil
}

// ManageKafkaSCRAMUsers  添加、更新或删除 Kafka SCRAM 用户。
func (k *Service) ManageKafkaSCRAMUsers(usersToUpsert map[string]string, usersToDelete []string) (kadm.AlteredUserSCRAMs, error) {
	kac := k.adminClient()
	if kac == nil {
		return nil, fmt.Errorf("please connect to a cluster first")
	}
	var upserts []kadm.UpsertSCRAM
	var deletes []kadm.DeleteSCRAM
	// 3. 准备要添加或更新的用户数据 (Upserts)
	for user, password := range usersToUpsert {
		// 默认使用 SCRAM-SHA-512，迭代次数为 4096
		upsert := kadm.UpsertSCRAM{
			User:       user,
			Password:   password,
			Mechanism:  kadm.ScramSha512,
			Iterations: 4096,
		}
		upserts = append(upserts, upsert)
	}

	// 4. 准备要删除的用户数据 (Deletes)
	for _, user := range usersToDelete {
		// 删除时，需要指定要删除的凭据机制
		del := kadm.DeleteSCRAM{
			User:      user,
			Mechanism: kadm.ScramSha512, // 假设删除的是 SHA-512 的凭据
		}
		// 如果你的环境中同时存在 SHA-256 和 SHA-512 的同名用户，
		// 你可能需要更复杂的逻辑来决定删除哪一个，或者两个都删除。
		// 例如：
		// deletes = append(deletes, kadm.DeleteSCRAM{User: user, Mechanism: kadm.ScramSha256})
		// deletes = append(deletes, kadm.DeleteSCRAM{User: user, Mechanism: kadm.ScramSha512})
		deletes = append(deletes, del)
	}

	// 5. 调用 AlterUserSCRAMs 函数
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// 同时传入删除列表和更新/插入列表
	results, err := kac.AlterUserSCRAMs(ctx, deletes, upserts)
	if err != nil {
		return nil, fmt.Errorf("修改 SCRAM 用户失败: %v", err)
	}

	return results, nil
}
