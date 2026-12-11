package service

import (
	"app/backend/utils/compress"
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

func TestFakeReplayPreservesWirePayload(t *testing.T) {
	gzipped, err := compress.Gzip([]byte("shown without gzip"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, decompress, decode, shown string
		key, value                      []byte
	}{
		{"compressed with binary key", "gzip", "utf8", "shown without gzip", []byte{0xff, 0, 0xfe}, gzipped},
		{"base64 display", "", "base64", "hi", []byte("key"), []byte("aGk=")},
		{"schema registry JSON", "", "sr_json", `{"hello":"kafka"}`, []byte("key"), append([]byte{0, 0, 0, 0, 1}, `{"hello":"kafka"}`...)},
		{"non-UTF-8 value", "", "utf8", "\xff\x00", []byte("key"), []byte{0xff, 0}},
		{"tombstone while decoding", "gzip", "avro", "", []byte("delete-me"), nil},
		{"keyless record", "", "utf8", "text", nil, []byte("text")},
		{"empty but not null", "", "utf8", "", []byte{}, []byte{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const source, target = "wire-source", "wire-target"
			s, broker := newFakeCluster(t, source)
			t.Cleanup(func() { s.Close(context.Background()) })
			mustOk(t, "create single-partition target", s.CreateTopics([]string{target}, 1, 1, nil).Err)
			_, client := s.clients()
			headers := []kgo.RecordHeader{{Key: "tag", Value: []byte{0xff}}, {Key: "tag"}}
			original := &kgo.Record{Topic: source, Key: tt.key, Value: tt.value, Headers: headers}
			writeCtx, cancelWrite := context.WithTimeout(t.Context(), 5*time.Second)
			err := client.ProduceSync(writeCtx, original).FirstErr()
			cancelWrite()
			if err != nil {
				t.Fatal(err)
			}
			res := s.Consumer(source, "", 1, 5, tt.decompress, "", false, false, 0, -1, tt.decode)
			mustOk(t, "Consumer", res.Err)
			if len(res.Results) != 1 || res.Results[0].(map[string]any)["Value"] != tt.shown {
				t.Fatalf("unexpected displayed rows: %v", res.Results)
			}
			// Pass through JSON just like the Wails UI (which replaces invalid UTF-8).
			payload, err := json.Marshal(res.Results)
			if err != nil {
				t.Fatal(err)
			}
			var rows []any
			if err := json.Unmarshal(payload, &rows); err != nil {
				t.Fatal(err)
			}
			mustOk(t, "ReproduceMessages", s.ReproduceMessages(target, rows).Err)
			// Read the destination directly from Kafka, not through the display decoder.
			reader, err := kgo.NewClient(
				kgo.SeedBrokers(broker.ListenAddrs()...),
				kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{target: {0: kgo.NewOffset().At(0)}}),
				kgo.FetchMaxWait(200*time.Millisecond),
			)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			readCtx, cancelRead := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancelRead()
			fetch := reader.PollRecords(readCtx, 1)
			if err := fetch.Err(); err != nil {
				t.Fatal(err)
			}
			records := fetch.Records()
			if len(records) != 1 {
				t.Fatalf("replayed %d records, want 1", len(records))
			}
			got := records[0]
			if !reflect.DeepEqual(got.Key, tt.key) || !reflect.DeepEqual(got.Value, tt.value) || !reflect.DeepEqual(got.Headers, headers) {
				t.Fatalf("replay changed payload: key=%#v value=%#v headers=%#v, want %#v / %#v / %#v", got.Key, got.Value, got.Headers, tt.key, tt.value, headers)
			}
		})
	}
}

func TestBuildMessageRowDoesNotDuplicatePlainTextForReplay(t *testing.T) {
	var service Service
	row, err := service.buildMessageRow(&kgo.Record{Key: []byte("key"), Value: []byte("plain text")}, "", "utf8")
	if err != nil {
		t.Fatal(err)
	}
	if raw, ok := row["ReplayBytes"]; ok {
		t.Fatalf("plain text should not need extra replay data: %v", raw)
	}
}
