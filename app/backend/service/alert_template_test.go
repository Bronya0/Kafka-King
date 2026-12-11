package service

import (
	"app/backend/types"
	"encoding/json"
	"testing"
)

func TestAlertTemplatePreservesJSONFieldValues(t *testing.T) {
	req := types.AlertRequest{
		ConsumerGroup: "batch \"daily\"\\region\n{{threshold}} [lag]",
		TotalLag:      123,
		Threshold:     20,
	}
	for _, template := range []string{
		`{"group":"[group]","lag":"[total_lag]"}`,
		`{"group":"{{consumer_group}}","lag":{{total_lag}}}`,
	} {
		msg, err := prepareAlertMessage(req, template)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Group string          `json:"group"`
			Lag   json.RawMessage `json:"lag"`
		}
		if err := json.Unmarshal([]byte(msg), &body); err != nil {
			t.Fatalf("template %s rendered invalid JSON: %v", template, err)
		}
		if body.Group != req.ConsumerGroup {
			t.Fatalf("group = %q, want %q", body.Group, req.ConsumerGroup)
		}
		wantLag := `123`
		if template == `{"group":"[group]","lag":"[total_lag]"}` {
			wantLag = `"123"`
		}
		if string(body.Lag) != wantLag {
			t.Fatalf("lag = %s, want %s", body.Lag, wantLag)
		}
	}
}

func TestAlertTextDoesNotReinterpretInsertedData(t *testing.T) {
	req := types.AlertRequest{ConsumerGroup: "consumer [lag]", TotalLag: 7}
	msg, err := prepareAlertMessage(req, "Group: [group]\nLag: [lag]")
	if err != nil || msg != "Group: consumer [lag]\nLag: 7" {
		t.Fatalf("rendered %q, err=%v", msg, err)
	}
}

func TestAlertJSONTemplatePreservesTopicLinesAndTimestamp(t *testing.T) {
	req := types.AlertRequest{
		Timestamp: "time \"now\"\\path\n[topics]",
		TopicLags: []types.TopicAlertInfo{
			{TopicName: "topic-1", Lag: 2},
			{TopicName: "topic-2", Lag: 3},
		},
	}
	msg, err := prepareAlertMessage(req, `{"timestamp":"[timestamp]","topics":"[topics]"}`)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Timestamp string `json:"timestamp"`
		Topics    string `json:"topics"`
	}
	if err := json.Unmarshal([]byte(msg), &body); err != nil {
		t.Fatalf("alert rendered invalid JSON: %v", err)
	}
	if body.Timestamp != req.Timestamp || body.Topics != "  topic-1: 2\n  topic-2: 3" {
		t.Fatalf("unexpected timestamp or topics: %+v", body)
	}
}

func TestAlertPlainTemplateDoesNotEscapeDataAsJSON(t *testing.T) {
	req := types.AlertRequest{ConsumerGroup: `"literal" & <>`}
	msg, err := prepareAlertMessage(req, "[group]")
	if err != nil || msg != req.ConsumerGroup {
		t.Fatalf("rendered %q, err=%v", msg, err)
	}
}
