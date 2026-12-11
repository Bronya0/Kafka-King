package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"
)

func TestProduceRepeatedBoundsBatchesAndKeepsRecordOptions(t *testing.T) {
	ctx := t.Context()
	template := kgo.Record{Topic: "events", Partition: 2, Key: []byte("key"), Value: []byte("value"),
		Headers: []kgo.RecordHeader{{Key: "tag", Value: []byte("header")}}}
	var sizes []int
	produce := func(c context.Context, records ...*kgo.Record) kgo.ProduceResults {
		if c != ctx {
			t.Fatal("changed the overall deadline/context")
		}
		sizes = append(sizes, len(records))
		results := make(kgo.ProduceResults, len(records))
		for i, record := range records {
			if record.Topic != "events" || record.Partition != 2 || string(record.Key) != "key" || string(record.Value) != "value" ||
				len(record.Headers) != 1 || record.Headers[0].Key != "tag" || string(record.Headers[0].Value) != "header" {
				t.Fatalf("record options changed: %+v", record)
			}
			record.Partition = 0 // Franz-go fills record metadata on send. Do not share the record struct.
			results[i] = kgo.ProduceResult{Record: record}
		}
		return results
	}
	count := 2*produceBatchSize + 7
	if got, err := produceRepeated(ctx, produce, template, count); got != count || err != nil {
		t.Fatalf("acknowledgements = %d, err = %v, want %d", got, err, count)
	}
	if !slices.Equal(sizes, []int{produceBatchSize, produceBatchSize, 7}) {
		t.Fatalf("unexpected batch sizes: %v", sizes)
	}
}

func TestProduceRepeatedCountsPartialAcknowledgements(t *testing.T) {
	failure := errors.New("broker rejected the record")
	calls := 0
	produce := func(_ context.Context, records ...*kgo.Record) kgo.ProduceResults {
		calls++
		results := make(kgo.ProduceResults, len(records))
		if calls == 2 {
			results[1].Err = failure
		}
		return results
	}
	got, err := produceRepeated(t.Context(), produce, kgo.Record{}, 3*produceBatchSize)
	if got != 2*produceBatchSize-1 || !errors.Is(err, failure) || calls != 2 {
		t.Fatalf("partial send got %d acknowledgements, %d calls, err=%v", got, calls, err)
	}
}

func TestProduceRepeatedDoesNotStartAnotherBatchAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	produce := func(_ context.Context, records ...*kgo.Record) kgo.ProduceResults {
		calls++
		cancel()
		return make(kgo.ProduceResults, len(records))
	}
	got, err := produceRepeated(ctx, produce, kgo.Record{}, produceBatchSize+1)
	if got != produceBatchSize || !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("canceled send got %d acknowledgements, %d calls, err=%v", got, calls, err)
	}
}

func TestFakeProduceAcrossBatches(t *testing.T) {
	const topic, partition = "produce-many", 2
	s, _ := newFakeCluster(t, topic)
	t.Cleanup(func() { s.Close(context.Background()) })
	count := produceBatchSize + 5
	mustOk(t, "Produce", s.Produce(topic, "key", "value", partition, count, nil, "").Err)
	offsets := s.GetTopicOffsets([]string{topic}, "")
	mustOk(t, "GetTopicOffsets", offsets.Err)
	ends := offsetMap(t, offsets.Result, "end_map")
	for part := range int32(3) {
		var want int64
		if part == partition {
			want = int64(count)
		}
		if got := offsetAt(t, ends, topic, part); got != want {
			t.Fatalf("partition %d has %d messages, want %d", part, got, want)
		}
	}
}
