package service

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

func TestFakeConsumerExplicitStartOverridesCommit(t *testing.T) {
	const topic, group = "explicit-start", "with-commits"
	for _, tt := range []struct {
		name        string
		start, want int64
	}{
		{"positive", 1, 1},
		{"zero", 0, 0},
		{"unspecified", -1, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := newFakeCluster(t, topic)
			t.Cleanup(func() { s.Close(context.Background()) })
			mustOk(t, "Produce", s.Produce(topic, "k", "v", 0, 5, nil, "").Err)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var offsets kadm.Offsets
			offsets.AddOffset(topic, 0, 3, -1)
			if result, err := s.adminClient().CommitOffsets(ctx, group, offsets); err != nil || result.Error() != nil {
				t.Fatalf("seed group commit: %v, %v", err, result.Error())
			}
			// Repeated one-shot calls with identical settings should continue, not jump back.
			for want := tt.want; want < tt.want+2; want++ {
				res := s.Consumer(topic, group, 1, 5, "", "read_uncommitted", false, true, 0, tt.start, "utf8")
				mustOk(t, "Consumer", res.Err)
				if len(res.Results) != 1 || res.Results[0].(map[string]any)["Offset"] != want {
					t.Fatalf("want offset %d, got %v", want, res.Results)
				}
			}
		})
	}
}

func TestFakeProduceRejectsInvalidExplicitPartition(t *testing.T) {
	const topic = "explicit-partition"
	s, _ := newFakeCluster(t, topic)
	t.Cleanup(func() { s.Close(context.Background()) })
	if res := s.Produce(topic, "key", "value", 3, 1, nil, ""); !strings.Contains(res.Err, "partition") {
		t.Errorf("expected an invalid partition error, got %q", res.Err)
	}
	assertEmptyTopic(t, s, topic)
}

func TestFakeProduceWithoutKey(t *testing.T) {
	const topic = "no-key"
	s, _ := newFakeCluster(t, topic)
	t.Cleanup(func() { s.Close(context.Background()) })
	mustOk(t, "Produce", s.Produce(topic, "", "value", 0, 1, nil, "").Err)
	cl, err := s.newConsumerClient(topic, "__kafka_king_auto_generate__", "", false, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fetch := cl.PollRecords(ctx, 1)
	if err := fetch.Err(); err != nil {
		t.Fatal(err)
	}
	if records := fetch.Records(); len(records) != 1 || records[0].Key != nil {
		t.Fatalf("expected keyless record (null key), got %+v", records)
	}
}

func TestFakeReplayRejectsMalformedBatchBeforeProducing(t *testing.T) {
	s, _ := newFakeCluster(t, "replay-target")
	t.Cleanup(func() { s.Close(context.Background()) })
	for _, badRow := range []any{
		"not a row",
		map[string]any{"Key": "key"},
		map[string]any{"Key": 42, "Value": "value"},
		map[string]any{"Key": "key", "Value": "value", "Headers": `{"bad":`},
		map[string]any{"Key": "key", "Value": "value", replayBytesField: nil},
		map[string]any{"Key": "key", "Value": "value", replayBytesField: map[string]any{"Value": "invalid!"}},
		map[string]any{"Key": "key", "Value": "value", replayBytesField: map[string]any{"Key": 42}},
		map[string]any{"Key": "key", "Value": "value", replayBytesField: map[string]any{"Other": nil}},
	} {
		res := s.ReproduceMessages("replay-target", []any{map[string]any{"Key": "valid", "Value": "valid"}, badRow})
		if res.Err == "" {
			t.Errorf("malformed row was accepted: %#v", badRow)
		}
	}
	assertEmptyTopic(t, s, "replay-target")
}

func TestReplayHeaderRoundTrip(t *testing.T) {
	want := []kgo.RecordHeader{
		{Key: "dup", Value: []byte("one")},
		{Key: "dup", Value: []byte("two")},
		{Key: "nil"},
		{Key: "empty", Value: []byte{}},
		{Key: "binary", Value: []byte{0, 255, 128}},
	}
	s, _ := newFakeCluster(t, "header-target")
	t.Cleanup(func() { s.Close(context.Background()) })
	row, err := s.buildMessageRow(&kgo.Record{Headers: want}, "", "utf8")
	if err != nil {
		t.Fatal(err)
	}
	mustOk(t, "Replay", s.ReproduceMessages("header-target", []any{row}).Err)
	cl, err := s.newConsumerClient("header-target", "__kafka_king_auto_generate__", "", false, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fetch := cl.PollRecords(ctx, 1)
	if err := fetch.Err(); err != nil {
		t.Fatal(err)
	}
	if r := fetch.Records(); len(r) != 1 || !reflect.DeepEqual(r[0].Headers, want) {
		t.Fatalf("replayed headers did not match input: %v", fetch.Records())
	}
}

func assertEmptyTopic(t *testing.T, s *Service, topic string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	end, err := s.adminClient().ListEndOffsets(ctx, topic)
	if err != nil || end.Error() != nil {
		t.Fatalf("list end offsets: %v, %v", err, end.Error())
	}
	for partition, offset := range end[topic] {
		if offset.Offset != 0 {
			t.Errorf("unexpected write to %s-%d: end offset %d", topic, partition, offset.Offset)
		}
	}
}

func TestFakeOneShotDecodeFailureDoesNotAdvanceRetry(t *testing.T) {
	const topic, group = "decode-retry", "retry-group"
	s, _ := newFakeCluster(t, topic)
	t.Cleanup(func() { s.Close(context.Background()) })
	mustOk(t, "Produce", s.Produce(topic, "k", "not gzip", 0, 2, nil, "").Err)
	if res := s.Consumer(topic, group, 1, 5, "gzip", "", true, false, 0, -1, "utf8"); !strings.Contains(res.Err, "decompress failed") {
		t.Fatalf("expected decompression error, got %q", res.Err)
	}
	res := s.Consumer(topic, group, 1, 5, "", "", true, false, 0, -1, "utf8")
	mustOk(t, "Consumer retry", res.Err)
	if len(res.Results) != 1 || res.Results[0].(map[string]any)["Offset"] != int64(0) {
		t.Fatalf("retry skipped the failed record: %v", res.Results)
	}
}

func TestFakeStreamDecodeFailureLeavesOffsetsUncommitted(t *testing.T) {
	const topic, group, id = "decode-stream", "stream-group", "bad-decoder"
	s, _ := newFakeCluster(t, topic)
	mustOk(t, "Produce", s.Produce(topic, "k", "not gzip", 0, 1, nil, "").Err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var offsets kadm.Offsets
	offsets.AddOffset(topic, 0, 0, -1)
	if result, err := s.adminClient().CommitOffsets(ctx, group, offsets); err != nil || result.Error() != nil {
		t.Fatalf("seed group commit: %v, %v", err, result.Error())
	}
	failure, ended := make(chan string, 2), make(chan struct{}, 1)
	s.eventHook = func(name string, data any) {
		switch name {
		case "consumer-err":
			failure <- data.(streamErrEvent).Err
		case "consumer-end":
			ended <- struct{}{}
		}
	}
	defer s.Close(context.Background())
	mustOk(t, "StartStreamConsumer", s.StartStreamConsumer(id, topic, group, 1, 1, "gzip", "", true, false, 0, -1, "utf8").Err)
	select {
	case <-ended:
		select {
		case text := <-failure:
			if !strings.Contains(text, "decompress failed") {
				t.Errorf("unexpected stream error: %s", text)
			}
		default:
			t.Error("stream ended without reporting decode failure")
		}
	case <-ctx.Done():
		t.Error("stream did not stop after rejecting a batch")
	}
	result := s.GetTopicOffsets([]string{topic}, group)
	mustOk(t, "GetTopicOffsets", result.Err)
	if got := offsetAt(t, offsetMap(t, result.Result, "commit_map"), topic, 0); got != 0 {
		t.Errorf("stream committed an unreadable message: got %d, want 0", got)
	}
}

func TestFakeQueuedOneShotRefusesReplacedConnection(t *testing.T) {
	const topic = "queued"
	s, _ := newFakeCluster(t, topic)
	t.Cleanup(func() { s.Close(context.Background()) })
	_, old := s.clients()
	_, other := newFakeCluster(t, topic)
	mustOk(t, "switch", s.SetConnect("test", map[string]any{"bootstrap_servers": strings.Join(other.ListenAddrs(), ",")}, false).Err)
	if cl, err := s.oneShotFor(old, "old-key", topic, "group", "", false, 0, -1); cl != nil || err == nil {
		t.Fatalf("queued request used replacement connection: client %v, err %v", cl, err)
	}
}

func TestFakeDirectConsumeCanRetryLatestAfterDecodeFailure(t *testing.T) {
	const topic = "retry-direct-latest"
	s, broker := newFakeCluster(t, topic)
	t.Cleanup(func() { s.Close(context.Background()) })
	started := make(chan struct{}, 1)
	broker.ControlKey(int16(kmsg.Fetch), func(req kmsg.Request) (kmsg.Response, error, bool) {
		started <- struct{}{}
		broker.DropControl()
		return nil, nil, false
	})
	first := make(chan string, 1)
	go func() {
		res := s.Consumer(topic, "", 1, 5, "gzip", "", true, true, 0, -1, "utf8")
		first <- res.Err
	}()
	select {
	case <-started: // Wait until the consumer has positioned itself at the end.
	case <-time.After(5 * time.Second):
		t.Fatal("direct consumer did not start fetching")
	}
	mustOk(t, "produce for latest consumer", s.Produce(topic, "key", "not gzip", 0, 1, nil, "").Err)
	select {
	case err := <-first:
		if !strings.Contains(err, "decompress failed") {
			t.Fatalf("expected decode error, got %q", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("latest poll did not finish")
	}

	// Preserve both the legacy empty-group settings and explicit Direct Consume.
	// Passing isCommit must not attempt a group commit for either spelling.
	res := s.Consumer(topic, "__kafka_king_auto_generate__", 1, 1, "", "", true, true, 0, -1, "utf8")
	mustOk(t, "retry decode without changing start position", res.Err)
	if len(res.Results) != 1 || res.Results[0].(map[string]any)["Value"] != "not gzip" {
		t.Fatalf("retry skipped the unread record: %v", res.Results)
	}
}

func TestFakeOneShotPartialRetryDoesNotCommitUnreadRecords(t *testing.T) {
	const topic, group = "retry-shorter", "retry-shorter-group"
	s, _ := newFakeCluster(t, topic)
	t.Cleanup(func() { s.Close(context.Background()) })
	mustOk(t, "Produce", s.Produce(topic, "key", "not gzip", 0, 2, nil, "").Err)
	mustOk(t, "seed committed offset", s.ResetGroupOffsets(group, []string{topic}, "start", 0).Err)

	res := s.Consumer(topic, group, 2, 5, "gzip", "", true, false, 0, -1, "utf8")
	if !strings.Contains(res.Err, "decompress failed") || s.oneShot == nil || len(s.oneShot.pending) != 2 {
		t.Fatalf("want both failed records to be retained: %v", res)
	}
	for i := range 2 {
		res := s.Consumer(topic, group, 1, 5, "", "", true, false, 0, -1, "utf8")
		mustOk(t, "retry decode", res.Err)
		if len(res.Results) != 1 || res.Results[0].(map[string]any)["Offset"] != int64(i) {
			t.Fatalf("retry %d: unexpected records %v", i, res.Results)
		}
		offsets := s.GetTopicOffsets([]string{topic}, group)
		mustOk(t, "read committed offset", offsets.Err)
		if got, want := offsetAt(t, offsetMap(t, offsets.Result, "commit_map"), topic, 0), int64(i*2); got != want {
			t.Fatalf("retry %d committed offset %d, want %d", i, got, want)
		}
	}
}
