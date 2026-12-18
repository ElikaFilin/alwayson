package analyzer

import (
	"context"
	"testing"

	"github.com/triageagent-dev/alwayson/internal/llm"
)

type decisionLLM struct {
	response llm.Response
	err      error
	request  llm.Request
}

func (d *decisionLLM) Generate(_ context.Context, request llm.Request) (llm.Response, error) {
	d.request = request
	return d.response, d.err
}

func TestLLMDeciderParsesFencedJSON(t *testing.T) {
	model := &decisionLLM{response: llm.Response{
		Model: "qwen3:8b",
		Text:  "```json\n{\"severity\":\"critical\",\"reason\":\"checkout is unavailable\",\"probability\":0.9}\n```",
	}}
	decider := &LLMDecider{LLM: model, Model: "qwen3:8b"}
	decision, err := decider.Decide(context.Background(), DecisionInput{ServiceName: "checkout"})
	if err != nil {
		t.Fatal(err)
	}
	if decision.Severity != "critical" || decision.Reason != "checkout is unavailable" || decision.Probability != 0.9 || decision.Model != "qwen3:8b" {
		t.Fatalf("decision = %+v", decision)
	}
	if model.request.Model != "qwen3:8b" || model.request.System != decisionSystem || len(model.request.Turns) != 1 {
		t.Fatalf("request = %+v", model.request)
	}
}
