package service

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kmsg"
)

func TestFakeDeleteACLUsesExactResourcePattern(t *testing.T) {
	s, _ := newFakeCluster(t)
	t.Cleanup(func() { s.Close(context.Background()) })
	for _, pattern := range []kmsg.ACLResourcePatternType{kmsg.ACLResourcePatternTypeLiteral, kmsg.ACLResourcePatternTypePrefixed} {
		builder := kadm.NewACLs().Topics("orders").ResourcePatternType(pattern).
			Operations(kmsg.ACLOperationRead).Allow("User:alice").AllowHosts("*")
		res, err := s.adminClient().CreateACLs(t.Context(), builder)
		if err != nil || len(res) != 1 || res[0].Err != nil {
			t.Fatalf("seed %s ACL: %v, %v", pattern, res, err)
		}
	}

	got := s.GetAcls()
	mustOk(t, "GetAcls", got.Err)
	var prefix map[string]any
	for _, row := range got.Results {
		if acl := row.(map[string]any); acl["patternType"] == "PREFIXED" {
			prefix = acl
		}
	}
	if prefix == nil || len(got.Results) != 2 {
		t.Fatalf("fixture did not list both rules: %v", got.Results)
	}
	mustOk(t, "DeleteAcl(prefix)", s.DeleteAcl(prefix).Err)
	got = s.GetAcls()
	mustOk(t, "GetAcls after delete", got.Err)
	if len(got.Results) != 1 || got.Results[0].(map[string]any)["patternType"] != "LITERAL" {
		t.Fatalf("only the literal rule should remain: %v", got.Results)
	}
}

func TestFakeDeleteACLRejectsIncompleteOrNonExactFilter(t *testing.T) {
	s, broker := newFakeCluster(t)
	t.Cleanup(func() { s.Close(context.Background()) })
	// Invalid selections must never send a Kafka delete request.
	broker.ControlKey(int16(kmsg.DeleteACLs), func(req kmsg.Request) (kmsg.Response, error, bool) {
		t.Error("invalid ACL selection reached the broker")
		return req.ResponseKind(), nil, true
	})
	acl := map[string]any{
		"principal": "User:alice", "resourceType": "TOPIC", "resourceName": "orders",
		"operation": "READ", "permissionType": "ALLOW", "host": "*", "patternType": "LITERAL",
	}
	for field, values := range map[string][]any{
		"operation": {"", "ANY"}, "patternType": {"", "ANY", "MATCH"}, "host": {"", 123}, "resourceName": {""},
	} {
		for _, value := range values {
			candidate := maps.Clone(acl)
			candidate[field] = value
			if err := s.DeleteAcl(candidate).Err; err == "" {
				t.Errorf("accepted non-exact %s=%#v", field, value)
			}
		}
	}
}

func TestFakeACLCreateAndDeleteAllOperation(t *testing.T) {
	s, _ := newFakeCluster(t)
	t.Cleanup(func() { s.Close(context.Background()) })
	acl := map[string]any{
		"principal": "User:alice", "resourceType": "TOPIC", "resourceName": "orders",
		"operation": "ALL", "permissionType": "DENY", "host": "*", "patternType": "PREFIXED",
	}
	mustOk(t, "CreateAcl", s.CreateAcl(acl).Err)
	got := s.GetAcls()
	mustOk(t, "GetAcls", got.Err)
	if len(got.Results) != 1 || !maps.Equal(acl, got.Results[0].(map[string]any)) {
		t.Fatalf("ACL identity changed: got %v, want %v", got.Results, acl)
	}
	mustOk(t, "DeleteAcl", s.DeleteAcl(got.Results[0].(map[string]any)).Err)
	got = s.GetAcls()
	mustOk(t, "GetAcls after delete", got.Err)
	if len(got.Results) != 0 {
		t.Fatalf("expected no remaining ACLs, got %v", got.Results)
	}
}

func TestFakeDeleteACLReportsBrokerMatchError(t *testing.T) {
	s, broker := newFakeCluster(t)
	t.Cleanup(func() { s.Close(context.Background()) })
	detail := "error for the matching ACL"
	broker.ControlKey(int16(kmsg.DeleteACLs), func(req kmsg.Request) (kmsg.Response, error, bool) {
		res := req.ResponseKind().(*kmsg.DeleteACLsResponse)
		res.Results = []kmsg.DeleteACLsResponseResult{{MatchingACLs: []kmsg.DeleteACLsResponseResultMatchingACL{{
			ErrorCode: kerr.ClusterAuthorizationFailed.Code, ErrorMessage: &detail,
		}}}}
		return res, nil, true
	})
	got := s.DeleteAcl(map[string]any{
		"principal": "User:alice", "resourceType": "TOPIC", "resourceName": "orders",
		"operation": "READ", "permissionType": "ALLOW", "host": "*", "patternType": "LITERAL",
	})
	if !strings.Contains(got.Err, "CLUSTER_AUTHORIZATION_FAILED") || !strings.Contains(got.Err, detail) {
		t.Fatalf("broker's per-ACL error was hidden: %q", got.Err)
	}
}
