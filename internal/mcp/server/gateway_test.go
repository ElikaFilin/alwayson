package server

import (
	"testing"
)

func TestAllowReadOnly(t *testing.T) {
	allow := []string{"list_issues", "get_file_contents", "issue_read", "search_repositories", "pods_list", "pods_log", "resources_list", "get_events", "list_issue_comments"}
	deny := []string{"remember", "forget", "update_code_graph", "create_issue", "add_issue_comment", "update_file", "delete_file", "pods_exec", "resources_apply", "resources_delete", "configuration_view", "configuration_set", "merge_pull_request", "create_pull_request", "push_files", "run_workflow"}
	for _, n := range allow {
		if !AllowReadOnly(n) {
			t.Errorf("AllowReadOnly(%q) = false, want true", n)
		}
	}
	for _, n := range deny {
		if AllowReadOnly(n) {
			t.Errorf("AllowReadOnly(%q) = true, want false", n)
		}
	}
}

func TestCheckGitHubOwner(t *testing.T) {
	allow := []string{"triageagent-dev"}
	if err := CheckGitHubOwner(map[string]any{"owner": "triageagent-dev", "repo": "alwayson"}, allow); err != nil {
		t.Fatalf("allowed owner: %v", err)
	}
	if err := CheckGitHubOwner(map[string]any{"repo": "triageagent-dev/alwayson"}, allow); err != nil {
		t.Fatalf("allowed repo: %v", err)
	}
	if err := CheckGitHubOwner(map[string]any{"url": "https://github.com/triageagent-dev/alwayson"}, allow); err != nil {
		t.Fatalf("allowed url: %v", err)
	}
	if err := CheckGitHubOwner(map[string]any{"q": "foo"}, allow); err != nil {
		t.Fatalf("no owner should pass: %v", err)
	}
	if err := CheckGitHubOwner(map[string]any{"owner": "someone-else"}, allow); err == nil {
		t.Fatal("other owner must be rejected")
	}
	if err := CheckGitHubOwner(map[string]any{"url": "https://github.com/someone-else/repo"}, allow); err == nil {
		t.Fatal("other url must be rejected")
	}
}

func TestPinKubeContext(t *testing.T) {
	want := "gke_triage-agent-dev_europe-west3-a_trial"
	out, err := PinKubeContext(map[string]any{"name": "pods"}, want)
	if err != nil || out["context"] != want {
		t.Fatalf("missing context should be filled: %v %v", out, err)
	}
	out, err = PinKubeContext(map[string]any{"context": want}, want)
	if err != nil {
		t.Fatalf("same context: %v", err)
	}
	if _, err = PinKubeContext(map[string]any{"context": "gke_gfk-eco-ops-black-9258_europe-west3_panda"}, want); err == nil {
		t.Fatal("other context must be rejected")
	}
}

func TestUpstreamToolNameRoundTrip(t *testing.T) {
	if got := UpstreamToolName("k8s", "pods_list"); got != "k8s_pods_list" {
		t.Fatalf("name = %q", got)
	}
}
