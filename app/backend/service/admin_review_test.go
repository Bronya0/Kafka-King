package service

import (
	"context"
	"strings"
	"testing"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kmsg"
)

func TestFakeTopicConfigReturnsResourceError(t *testing.T) {
	const topic = "config-denied"
	s, broker := newFakeCluster(t, topic)
	t.Cleanup(func() { s.Close(context.Background()) })
	broker.ControlKey(int16(kmsg.DescribeConfigs), func(req kmsg.Request) (kmsg.Response, error, bool) {
		res := req.ResponseKind().(*kmsg.DescribeConfigsResponse)
		text := "denied by config policy"
		res.Resources = []kmsg.DescribeConfigsResponseResource{{
			ResourceType: kmsg.ConfigResourceTypeTopic, ResourceName: topic,
			ErrorCode: kerr.InvalidRequest.Code, ErrorMessage: &text,
		}}
		return res, nil, true
	})
	if got := s.GetTopicConfig(topic); !strings.Contains(got.Err, "denied by config policy") {
		t.Fatalf("resource error was lost: %+v", got)
	}
}

func TestFakeTopicOffsetsReturnsCommitReadError(t *testing.T) {
	const topic, group = "offsets-denied", "restricted-group"
	s, broker := newFakeCluster(t, topic)
	t.Cleanup(func() { s.Close(context.Background()) })
	broker.ControlKey(int16(kmsg.OffsetFetch), func(req kmsg.Request) (kmsg.Response, error, bool) {
		res := req.ResponseKind().(*kmsg.OffsetFetchResponse)
		if res.Version >= 8 {
			res.Groups = []kmsg.OffsetFetchResponseGroup{{Group: group, ErrorCode: kerr.GroupAuthorizationFailed.Code}}
		} else {
			res.ErrorCode = kerr.GroupAuthorizationFailed.Code
		}
		return res, nil, true
	})
	if got := s.GetTopicOffsets([]string{topic}, group); !strings.Contains(got.Err, "GROUP_AUTHORIZATION_FAILED") {
		t.Fatalf("commit read error was lost: %+v", got)
	}
}

func TestFakeDeleteQuotaUsesCompleteEntity(t *testing.T) {
	s, _ := newFakeCluster(t)
	t.Cleanup(func() { s.Close(context.Background()) })
	name := "alice,channel=x"
	single := map[string]*string{"user": &name}
	combo := map[string]*string{"user": &name, "client-id": nil}
	const key = "producer_byte_rate"
	mustOk(t, "add single quota", s.AlterQuotaEntity(single, []map[string]any{{"key": key, "value": 100}}).Err)
	mustOk(t, "add combined quota", s.AlterQuotaEntity(combo, []map[string]any{{"key": key, "value": 200}}).Err)
	got := s.GetQuotas()
	mustOk(t, "GetQuotas", got.Err)
	var toDelete map[string]*string
	for _, value := range got.Results {
		parts := value.(map[string]any)["entity_components"].(map[string]*string)
		if client, ok := parts["client-id"]; ok {
			if client != nil || parts["user"] == nil || *parts["user"] != name {
				t.Fatalf("quota identity was altered: %v", parts)
			}
			toDelete = parts
		}
	}
	if toDelete == nil {
		t.Fatalf("combined quota was not listed: %v", got.Results)
	}
	mustOk(t, "remove combined quota", s.AlterQuotaEntity(toDelete, []map[string]any{{"key": key, "remove": true}}).Err)
	got = s.GetQuotas()
	mustOk(t, "GetQuotas", got.Err)
	if len(got.Results) != 1 || got.Results[0].(map[string]any)["values"].(map[string]float64)[key] != 100 {
		t.Fatalf("expected only the original single quota, got %v", got.Results)
	}
}

func TestFakeDeleteRecordsRejectsOutOfRangeOffsetWithoutDeleting(t *testing.T) {
	const topic = "delete-offset-too-high"
	s, _ := newFakeCluster(t, topic)
	t.Cleanup(func() { s.Close(context.Background()) })
	mustOk(t, "produce p0", s.Produce(topic, "key", "value", 0, 8, nil, "").Err)
	mustOk(t, "produce p1", s.Produce(topic, "key", "value", 1, 3, nil, "").Err)

	if res := s.DeleteRecords(topic, []int32{0, 1}, 5); res.Err == "" {
		t.Error("explicit offset beyond a target partition's end was accepted")
	}
	offsets := s.GetTopicOffsets([]string{topic}, "")
	mustOk(t, "GetTopicOffsets", offsets.Err)
	starts := offsetMap(t, offsets.Result, "start_map")
	for _, partition := range []int32{0, 1} {
		if got := offsetAt(t, starts, topic, partition); got != 0 {
			t.Errorf("invalid request deleted records from partition %d: start %d", partition, got)
		}
	}
}
