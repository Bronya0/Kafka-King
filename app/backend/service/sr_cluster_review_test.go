package service

import (
	"app/backend/types"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/sr"
	"github.com/twmb/franz-go/pkg/sr/srfake"
)

func reviewHTTP(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv.URL
}

func reviewWait[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for local request")
		var zero T
		return zero
	}
}

func TestReviewSRSubjectMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, failedPath, wantErr string
	}{
		{name: "inherited compatibility"},
		{name: "compatibility failure", failedPath: "/config/orders-value", wantErr: "metadata unavailable"},
		{name: "versions failure", failedPath: "/subjects/orders-value/versions", wantErr: "metadata unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url := reviewHTTP(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.failedPath {
					http.Error(w, `{"error_code":50001,"message":"metadata unavailable"}`, http.StatusInternalServerError)
					return
				}
				switch r.URL.Path {
				case "/subjects":
					io.WriteString(w, `["orders-value"]`)
				case "/config/orders-value":
					if r.URL.Query().Get("defaultToGlobal") != "true" {
						http.Error(w, `{"error_code":40408,"message":"No subject compatibility configured"}`, http.StatusNotFound)
						return
					}
					io.WriteString(w, `{"compatibilityLevel":"FULL"}`)
				case "/subjects/orders-value/versions":
					io.WriteString(w, `[1,3]`)
				default:
					http.NotFound(w, r)
				}
			})
			s := NewKafkaService()
			mustOk(t, "SetSchemaRegistry", s.SetSchemaRegistry(url, "", "", false).Err)
			res := s.GetSRSubjects()
			if tc.wantErr != "" {
				if !strings.Contains(res.Err, tc.wantErr) || !strings.Contains(res.Err, "orders-value") {
					t.Fatalf("metadata failure not reported: %+v", res)
				}
				return
			}
			mustOk(t, "GetSRSubjects", res.Err)
			want := []any{map[string]any{"subject": "orders-value", "version_count": 2, "compatibility": "FULL"}}
			if !reflect.DeepEqual(res.Results, want) {
				t.Fatalf("subject metadata = %#v, want %#v", res.Results, want)
			}
		})
	}
}

func TestReviewSRVersionSelection(t *testing.T) {
	url := reviewHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/subjects":
			io.WriteString(w, `["orders-value"]`)
		case "/subjects/orders-value/versions":
			io.WriteString(w, `[3,1]`)
		case "/subjects/orders-value/versions/1":
			io.WriteString(w, `{"subject":"orders-value","version":1,"id":1,"schema":"\"int\""}`)
		case "/subjects/orders-value/versions/latest":
			io.WriteString(w, `{"subject":"orders-value","version":3,"id":2,"schema":"\"long\""}`)
		default:
			http.NotFound(w, r)
		}
	})
	s := NewKafkaService()
	mustOk(t, "SetSchemaRegistry", s.SetSchemaRegistry(url, "", "", false).Err)
	res := s.GetSRSchema("orders-value", -1)
	mustOk(t, "GetSRSchema", res.Err)
	if got := res.Result["version"]; got != 3 {
		t.Fatalf("latest version = %v, want 3", got)
	}
	res = s.GetSRSubjectVersions("orders-value")
	mustOk(t, "GetSRSubjectVersions", res.Err)
	if got := res.Result["versions"].([]int); !slices.Equal(got, []int{1, 3}) {
		t.Fatalf("versions = %v, want [1 3] in display order", got)
	}
}

func TestReviewSRPermanentlyDeleteSoftDeletedSubject(t *testing.T) {
	url := reviewHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/subjects":
			io.WriteString(w, `[]`)
		case r.Method == http.MethodDelete && r.URL.Path == "/subjects/orders-value":
			if r.URL.Query().Get("permanent") == "true" {
				io.WriteString(w, `[1,3]`)
				return
			}
			http.Error(w, `{"error_code":40404,"message":"Subject was already soft deleted"}`, http.StatusNotFound)
		default:
			http.NotFound(w, r)
		}
	})
	s := NewKafkaService()
	mustOk(t, "SetSchemaRegistry", s.SetSchemaRegistry(url, "", "", false).Err)
	res := s.DeleteSRSubject("orders-value", true)
	mustOk(t, "DeleteSRSubject(hard)", res.Err)
	if got := res.Result["deleted_versions"].([]int); !slices.Equal(got, []int{1, 3}) {
		t.Fatalf("permanently deleted versions = %v, want [1 3]", got)
	}
}

func TestReviewSRPendingConnectCannotOverwriteNewState(t *testing.T) {
	for _, replacement := range []string{"switch", "clear", "failed switch"} {
		t.Run(replacement, func(t *testing.T) {
			s := NewKafkaService()
			entered, release := make(chan struct{}), make(chan struct{})
			var signal, unblock sync.Once
			slowURL := reviewHTTP(t, func(w http.ResponseWriter, r *http.Request) {
				signal.Do(func() { close(entered) })
				select {
				case <-release:
					io.WriteString(w, `[]`)
				case <-r.Context().Done():
				}
			})
			finish := func() { unblock.Do(func() { close(release) }) }
			t.Cleanup(finish)
			reg := srfake.New()
			t.Cleanup(reg.Close)
			wantURL := ""
			if replacement == "failed switch" {
				mustOk(t, "SetSchemaRegistry(active)", s.SetSchemaRegistry(reg.URL(), "", "", false).Err)
				wantURL = reg.URL()
			}
			done := make(chan *types.ResultResp, 1)
			go func() { done <- s.SetSchemaRegistry(slowURL, "", "", false) }()
			reviewWait(t, entered)
			switch replacement {
			case "switch":
				mustOk(t, "SetSchemaRegistry(new)", s.SetSchemaRegistry(reg.URL(), "", "", false).Err)
				wantURL = reg.URL()
			case "clear":
				s.ClearSchemaRegistry()
			case "failed switch":
				denied := reviewHTTP(t, func(w http.ResponseWriter, r *http.Request) {
					http.Error(w, `{"error_code":401,"message":"authentication required"}`, http.StatusUnauthorized)
				})
				if rejected := s.SetSchemaRegistry(denied, "", "", false); rejected.Err == "" {
					t.Fatal("Registry probe unexpectedly succeeded")
				}
			}
			finish()
			if res := reviewWait(t, done); res.Err == "" {
				t.Error("superseded connection attempt reported success")
			}
			status := s.GetSRStatus().Result
			if status["url"] != wantURL || status["connected"] != (wantURL != "") {
				t.Fatalf("status after old probe completed = %v, want url %q", status, wantURL)
			}
		})
	}
}

func TestReviewSREmptyURLDoesNotClearActiveRegistry(t *testing.T) {
	reg := srfake.New()
	t.Cleanup(reg.Close)
	s := NewKafkaService()
	mustOk(t, "SetSchemaRegistry", s.SetSchemaRegistry(reg.URL(), "", "", false).Err)
	if res := s.SetSchemaRegistry("", "", "", false); res.Err == "" {
		t.Fatal("empty URL did not return a validation error")
	}
	status := s.GetSRStatus().Result
	if status["connected"] != true || status["url"] != reg.URL() {
		t.Fatalf("invalid URL changed active registry: %v", status)
	}
}

func TestReviewSRLateSchemaCannotPolluteNewRegistry(t *testing.T) {
	s := NewKafkaService()
	old := srfake.NewRegistry()
	old.SeedSchema("old-value", 1, 1, sr.Schema{Schema: `"boolean"`})
	newReg := srfake.New()
	t.Cleanup(newReg.Close)
	newReg.SeedSchema("new-value", 1, 1, sr.Schema{Schema: `"long"`})
	entered, release := make(chan struct{}), make(chan struct{})
	var signal, unblock sync.Once
	oldURL := reviewHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/schemas/ids/1" {
			signal.Do(func() { close(entered) })
			<-release
		}
		old.Handler().ServeHTTP(w, r)
	})
	finish := func() { unblock.Do(func() { close(release) }) }
	t.Cleanup(finish)
	mustOk(t, "SetSchemaRegistry(old)", s.SetSchemaRegistry(oldURL, "", "", false).Err)
	wire := []byte{0, 0, 0, 0, 1, 1} // true in old registry, -1 in new registry
	done := make(chan error, 1)
	go func() {
		_, err := s.decodeValue(wire, "avro")
		done <- err
	}()
	reviewWait(t, entered)
	mustOk(t, "SetSchemaRegistry(new)", s.SetSchemaRegistry(newReg.URL(), "", "", false).Err)
	finish()
	if err := reviewWait(t, done); err == nil {
		t.Error("old Registry reply used after switch")
	}
	if got, err := s.decodeValue(wire, "avro"); err != nil || got != "-1" {
		t.Fatalf("decode after registry switch = %q, %v; want -1", got, err)
	}
}

func TestReviewSRLateBrowseCannotReturnOldRegistry(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		load       func(*Service) string
	}{
		{"subjects", "/subjects/old-value/versions", func(s *Service) string { return s.GetSRSubjects().Err }},
		{"versions", "/subjects/old-value/versions", func(s *Service) string { return s.GetSRSubjectVersions("old-value").Err }},
		{"schema", "/subjects/old-value/versions/1", func(s *Service) string { return s.GetSRSchema("old-value", 1).Err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := srfake.NewRegistry()
			old.SeedSchema("old-value", 1, 1, sr.Schema{Schema: `"int"`})
			entered, release := make(chan struct{}), make(chan struct{})
			var signal, unblock sync.Once
			oldURL := reviewHTTP(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.path {
					signal.Do(func() { close(entered) })
					<-release
				}
				old.Handler().ServeHTTP(w, r)
			})
			finish := func() { unblock.Do(func() { close(release) }) }
			t.Cleanup(finish)
			newReg := srfake.New()
			t.Cleanup(newReg.Close)
			s := NewKafkaService()
			mustOk(t, "SetSchemaRegistry(old)", s.SetSchemaRegistry(oldURL, "", "", false).Err)
			done := make(chan string, 1)
			go func() { done <- tc.load(s) }()
			reviewWait(t, entered)
			mustOk(t, "SetSchemaRegistry(new)", s.SetSchemaRegistry(newReg.URL(), "", "", false).Err)
			finish()
			if err := reviewWait(t, done); err == "" {
				t.Fatal("browse request reported success with a reply from a previous Registry")
			}
		})
	}
}

func TestReviewSRAvroWireTypes(t *testing.T) {
	reg := srfake.New()
	t.Cleanup(reg.Close)
	reg.SeedSchema("binary-value", 1, 1, sr.Schema{Schema: `"bytes"`})
	reg.SeedSchema("json-value", 1, 2, sr.Schema{Type: sr.TypeJSON, Schema: `{"type":"string"}`})
	s := NewKafkaService()
	mustOk(t, "SetSchemaRegistry", s.SetSchemaRegistry(reg.URL(), "", "", false).Err)
	t.Run("raw top-level bytes", func(t *testing.T) {
		if got, err := s.decodeValue([]byte{0, 0, 0, 0, 1, 'a', 'b', 'c'}, "avro"); err != nil || got != `"YWJj"` {
			t.Fatalf("Confluent Avro bytes = %q, %v; want base64 of abc", got, err)
		}
	})
	t.Run("reject non-Avro schema", func(t *testing.T) {
		if got, err := s.decodeValue([]byte{0, 0, 0, 0, 2, '"', 'x', '"'}, "avro"); err == nil || !strings.Contains(err.Error(), "JSON") {
			t.Fatalf("Avro decode with a JSON schema = %q, %v; want schema type error", got, err)
		}
	})
}

func TestReviewSRAvroUsesResolvedReferences(t *testing.T) {
	reg := srfake.NewRegistry()
	reg.SeedSchema("customer", 1, 1, sr.Schema{Schema: `{"type":"record","name":"ReviewCustomer","fields":[{"name":"name","type":"string"}]}`})
	reg.SeedSchema("orders-value", 1, 2, sr.Schema{
		Schema:     `{"type":"record","name":"ReviewOrder","fields":[{"name":"customer","type":"ReviewCustomer"}]}`,
		References: []sr.SchemaReference{{Name: "ReviewCustomer", Subject: "customer", Version: 1}},
	})
	url := reviewHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/schemas/ids/2" && r.URL.Query().Get("format") == "resolved" {
			io.WriteString(w, `{"schema":"{\"type\":\"record\",\"name\":\"ReviewOrder\",\"fields\":[{\"name\":\"customer\",\"type\":{\"type\":\"record\",\"name\":\"ReviewCustomer\",\"fields\":[{\"name\":\"name\",\"type\":\"string\"}]}}]}"}`)
			return
		}
		reg.Handler().ServeHTTP(w, r)
	})
	s := NewKafkaService()
	mustOk(t, "SetSchemaRegistry", s.SetSchemaRegistry(url, "", "", false).Err)
	if got, err := s.decodeValue([]byte{0, 0, 0, 0, 2, 4, 'o', 'k'}, "avro"); err != nil || got != `{"customer":{"name":"ok"}}` {
		t.Fatalf("referenced Avro record = %q, %v", got, err)
	}
}

func TestReviewSRProtobufOmitsWireIndexes(t *testing.T) {
	s := NewKafkaService()
	for _, indexes := range [][]int{{0}, {1, 3}} {
		wire, err := (&sr.ConfluentHeader{}).AppendEncode(nil, 12, indexes)
		if err != nil {
			t.Fatal(err)
		}
		wire = append(wire, 8, 42) // field 1, varint value 42
		if got, err := s.decodeValue(wire, "sr_pb"); err != nil || got != "schemaId=12\npayload(hex)=082a" {
			t.Errorf("Protobuf at indexes %v = %q, %v; want payload 082a", indexes, got, err)
		}
	}
}

func TestReviewClusterListReassignments(t *testing.T) {
	s, broker := newFakeCluster(t, "review-a", "review-b")
	t.Cleanup(func() { s.Close(context.Background()) })
	broker.ControlKey(int16(kmsg.ListPartitionReassignments), func(request kmsg.Request) (kmsg.Response, error, bool) {
		broker.KeepControl()
		req := request.(*kmsg.ListPartitionReassignmentsRequest)
		res := req.ResponseKind().(*kmsg.ListPartitionReassignmentsResponse)
		for _, topic := range []string{"review-b", "review-a"} {
			rt := kmsg.ListPartitionReassignmentsResponseTopic{Topic: topic}
			for _, p := range []int32{2, 0} {
				if req.Topics == nil || slices.ContainsFunc(req.Topics, func(rt kmsg.ListPartitionReassignmentsRequestTopic) bool {
					return rt.Topic == topic && slices.Contains(rt.Partitions, p)
				}) {
					rt.Partitions = append(rt.Partitions, kmsg.ListPartitionReassignmentsResponseTopicPartition{
						Partition: p, Replicas: []int32{0, 1}, AddingReplicas: []int32{1}, RemovingReplicas: []int32{0},
					})
				}
			}
			if len(rt.Partitions) > 0 {
				res.Topics = append(res.Topics, rt)
			}
		}
		return res, nil, true
	})
	for _, tc := range []struct {
		name   string
		topics []string
		want   []string
	}{
		{"all", nil, []string{"review-a:0", "review-a:2", "review-b:0", "review-b:2"}},
		{"filtered", []string{"review-b"}, []string{"review-b:0", "review-b:2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := s.ListReassignments(tc.topics)
			mustOk(t, "ListReassignments", res.Err)
			var got []string
			for _, row := range res.Result["reassignments"].([]any) {
				p := row.(map[string]any)
				got = append(got, fmt.Sprintf("%s:%d", p["topic"], p["partition"]))
				if !reflect.DeepEqual(p["adding"], []int32{1}) || !reflect.DeepEqual(p["removing"], []int32{0}) {
					t.Errorf("incorrect reassignment state: %v", p)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("reassignments = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReviewClusterRejectInvalidReassignmentKeys(t *testing.T) {
	s, broker := newFakeCluster(t, "review-orders")
	t.Cleanup(func() { s.Close(context.Background()) })
	var calls atomic.Int32
	broker.ControlKey(int16(kmsg.AlterPartitionAssignments), func(kmsg.Request) (kmsg.Response, error, bool) {
		broker.KeepControl()
		calls.Add(1)
		return nil, nil, false
	})
	for _, assignments := range []map[string][]int32{
		{"0-old": {0}, "2": {0}},
		{"-1": {0}},
		{"0": {0}, "00": {0}},
	} {
		if res := s.AlterPartitionReassignments("review-orders", assignments); res.Err == "" {
			t.Errorf("accepted invalid partition keys in %v", assignments)
		}
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("invalid assignments sent %d write requests", got)
	}
}

func TestReviewClusterReportsEveryReassignmentFailure(t *testing.T) {
	s, _ := newFakeCluster(t, "review-orders")
	t.Cleanup(func() { s.Close(context.Background()) })
	res := s.AlterPartitionReassignments("review-orders", map[string][]int32{"0": nil, "2": nil})
	if !strings.Contains(res.Err, "partition 0:") || !strings.Contains(res.Err, "partition 2:") {
		t.Fatalf("not all partition errors reported: %q", res.Err)
	}
}

func TestReviewClusterQuotaRejectsInvalidRemoveFlag(t *testing.T) {
	s, _ := newFakeCluster(t)
	t.Cleanup(func() { s.Close(context.Background()) })
	res := s.AlterQuota("user", "alice", []map[string]any{{"key": "producer_byte_rate", "value": 100, "remove": "true"}})
	if res.Err == "" {
		t.Error("malformed remove flag was accepted")
	}
	quotas := s.GetQuotas()
	mustOk(t, "GetQuotas", quotas.Err)
	if len(quotas.Results) != 0 {
		t.Fatalf("malformed remove flag wrote a quota: %v", quotas.Results)
	}
}

func TestReviewClusterQuotaShowsBrokerReason(t *testing.T) {
	s, broker := newFakeCluster(t)
	t.Cleanup(func() { s.Close(context.Background()) })
	broker.ControlKey(int16(kmsg.AlterClientQuotas), func(request kmsg.Request) (kmsg.Response, error, bool) {
		res := request.ResponseKind().(*kmsg.AlterClientQuotasResponse)
		reason := "Quota must be an integral value"
		name := "alice"
		res.Entries = []kmsg.AlterClientQuotasResponseEntry{{
			Entity:       []kmsg.AlterClientQuotasResponseEntryEntity{{Type: "user", Name: &name}},
			ErrorCode:    kerr.InvalidRequest.Code,
			ErrorMessage: &reason,
		}}
		return res, nil, true
	})
	res := s.AlterQuota("user", "alice", []map[string]any{{"key": "producer_byte_rate", "value": 1.5}})
	if !strings.Contains(res.Err, "Quota must be an integral value") {
		t.Fatalf("broker's error reason lost: %q", res.Err)
	}
}
