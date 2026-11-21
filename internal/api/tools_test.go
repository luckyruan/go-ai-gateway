package api

import (
	"github.com/interview/go-ai-gateway/internal/domain"
	"testing"
)

func TestCalculator(t *testing.T) {
	result, err := executeTool(domain.FunctionCall{Name: "calculator", Arguments: `{"a":6,"b":7,"operator":"*"}`})
	if err != nil || result != "42" {
		t.Fatalf("result=%s err=%v", result, err)
	}
}
func TestCalculatorRejectsDivisionByZero(t *testing.T) {
	_, err := executeTool(domain.FunctionCall{Name: "calculator", Arguments: `{"a":1,"b":0,"operator":"/"}`})
	if err == nil {
		t.Fatal("expected error")
	}
}
