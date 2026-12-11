package service

import (
	"app/backend/types"
	"context"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

func assertTopicCacheRows(t *testing.T, resp *types.ResultsResp, want map[string]int) {
	t.Helper()
	mustOk(t, "GetTopics", resp.Err)
	got := make(map[string]int, len(resp.Results))
	for _, row := range resp.Results {
		m := row.(map[string]any)
		got[m["topic"].(string)] = m["partition_count"].(int)
	}
	if !maps.Equal(got, want) {
		t.Fatalf("topic list = %v, want %v", got, want)
	}
}

func TestTopicCacheRefreshAfterWrite(t *testing.T) {
	for _, tc := range []struct {
		name    string
		write   func(*Service) *types.ResultResp
		want    map[string]int
		wantErr bool
	}{
		{"create", func(s *Service) *types.ResultResp { return s.CreateTopics([]string{"created"}, 2, 1, nil) }, map[string]int{"seeded": 3, "created": 2}, false},
		{"delete", func(s *Service) *types.ResultResp { return s.DeleteTopic([]string{"seeded"}) }, map[string]int{}, false},
		{"grow", func(s *Service) *types.ResultResp { return s.CreatePartitions([]string{"seeded"}, 2) }, map[string]int{"seeded": 5}, false},
		{"partial delete", func(s *Service) *types.ResultResp { return s.DeleteTopic([]string{"seeded", "missing"}) }, map[string]int{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newFakeCluster(t, "seeded")
			t.Cleanup(func() { s.Close(t.Context()) })
			assertTopicCacheRows(t, s.GetTopics(false), map[string]int{"seeded": 3})
			resp := tc.write(s)
			if (resp.Err != "") != tc.wantErr {
				t.Fatalf("write error = %q, want error: %v", resp.Err, tc.wantErr)
			}
			assertTopicCacheRows(t, s.GetTopics(false), tc.want)
		})
	}
}

// Pause a metadata read after the response has reached the client. Unlike a
// delayed broker reply, those bytes remain available after Client.Close.
type topicCacheReadGate struct {
	armed   atomic.Bool
	arrived chan struct{}
	resume  context.Context
}

func (g *topicCacheReadGate) OnBrokerRead(_ kgo.BrokerMetadata, key int16, _ int, _, _ time.Duration, err error) {
	if key == int16(kmsg.Metadata) && err == nil && g.armed.CompareAndSwap(true, false) {
		close(g.arrived)
		<-g.resume.Done()
	}
}

func newGatedTopicCacheService(t *testing.T) (*Service, *kfake.Cluster, *topicCacheReadGate, context.CancelFunc) {
	t.Helper()
	c := kfake.MustCluster(kfake.NumBrokers(1), kfake.SeedTopics(3, "original"))
	t.Cleanup(c.Close)
	ctx, resume := context.WithCancel(t.Context())
	gate := &topicCacheReadGate{arrived: make(chan struct{}), resume: ctx}
	client, err := kgo.NewClient(kgo.SeedBrokers(c.ListenAddrs()...), kgo.WithHooks(gate))
	if err != nil {
		resume()
		t.Fatal(err)
	}
	s := NewKafkaService()
	s.client, s.kac = client, kadm.NewClient(client)
	t.Cleanup(func() { s.Close(t.Context()) })
	t.Cleanup(resume)
	// Discover the controller without warming the all-topics metadata cache.
	if _, err := s.kac.BrokerMetadata(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s, c, gate, resume
}

func (g *topicCacheReadGate) startRefresh(t *testing.T, s *Service) <-chan *types.ResultsResp {
	t.Helper()
	g.armed.Store(true)
	done := make(chan *types.ResultsResp, 1)
	go func() { done <- s.GetTopics(true) }()
	awaitTopicCacheEvent(t, g.arrived, "metadata response")
	return done
}

func awaitTopicCacheEvent[T any](t *testing.T, ch <-chan T, event string) T {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", event)
		var zero T
		return zero
	}
}

func TestTopicCacheRejectsRefreshFromPreviousCluster(t *testing.T) {
	next := kfake.MustCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, "replacement"))
	t.Cleanup(next.Close)
	s, _, gate, resume := newGatedTopicCacheService(t)
	done := gate.startRefresh(t, s)
	switched := make(chan *types.ResultResp, 1)
	go func() {
		switched <- s.SetConnect("replacement", map[string]any{
			"bootstrap_servers": strings.Join(next.ListenAddrs(), ","),
		}, false)
	}()
	mustOk(t, "SetConnect", awaitTopicCacheEvent(t, switched, "connection switch").Err)
	resume()
	late := awaitTopicCacheEvent(t, done, "previous cluster refresh")
	assertTopicCacheRows(t, s.GetTopics(false), map[string]int{"replacement": 1})
	if late.Err == "" || len(late.Results) != 0 {
		t.Fatalf("previous cluster refresh returned %v with error %q", late.Results, late.Err)
	}
}

func TestTopicCacheDoesNotStoreRefreshStartedDuringWrite(t *testing.T) {
	s, c, gate, resume := newGatedTopicCacheService(t)
	writePending := make(chan struct{})
	ctx, allowWrite := context.WithCancel(t.Context())
	defer allowWrite()
	c.ControlKey(int16(kmsg.CreateTopics), func(kmsg.Request) (kmsg.Response, error, bool) {
		c.DropControl()
		c.SleepControl(func() {
			close(writePending)
			<-ctx.Done()
		})
		return nil, nil, false
	})
	written := make(chan *types.ResultResp, 1)
	go func() { written <- s.CreateTopics([]string{"created"}, 1, 1, nil) }()
	awaitTopicCacheEvent(t, writePending, "pending topic creation")
	done := gate.startRefresh(t, s)
	allowWrite()
	mustOk(t, "CreateTopics", awaitTopicCacheEvent(t, written, "topic creation").Err)
	resume()
	assertTopicCacheRows(t, awaitTopicCacheEvent(t, done, "in-flight refresh"), map[string]int{"original": 3})
	assertTopicCacheRows(t, s.GetTopics(false), map[string]int{"original": 3, "created": 1})
}
