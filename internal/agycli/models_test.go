package agycli

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// What agy 1.5.29 printed on 2026-12-14, cut short, with what it says while
// it fetches and Windows line ends.
const listOf1529 = "gemini-4-neon-high\tGemini 4 Neon (High)\r\ngemini-4-carbon-medium\tGemini 4 Carbon (Medium)\r\nclaude-sonnet-5-5-high\tClaude Sonnet 5.5 (High)\r\nFetching available models...\r\n\r\n"

func TestReadModels(t *testing.T) {
	want := []Model{{"gemini-4-neon-high", "Gemini 4 Neon (High)"}, {"gemini-4-carbon-medium", "Gemini 4 Carbon (Medium)"}, {"claude-sonnet-5-5-high", "Claude Sonnet 5.5 (High)"}}
	if got := ReadModels([]byte(listOf1529)); !reflect.DeepEqual(got, want) {
		t.Errorf("models %+v", got)
	}
	if got := ReadModels([]byte("only-an-id\t\n")); len(got) != 1 || got[0].Name != "only-an-id" {
		t.Errorf("a model with no name: %+v", got)
	}
}

func TestModels(t *testing.T) {
	was := listModels
	t.Cleanup(func() { listModels = was })
	listModels = func(context.Context) ([]byte, error) { return []byte(listOf1529), nil }
	if models, err := Models(context.Background()); err != nil || len(models) != 3 {
		t.Errorf("models %v, %v", models, err)
	}
	listModels = func(context.Context) ([]byte, error) { return []byte("Fetching available models...\n"), nil }
	if _, err := Models(context.Background()); err == nil || !strings.Contains(err.Error(), "logged in") {
		t.Errorf("none listed: %v", err)
	}
	listModels = func(context.Context) ([]byte, error) { return nil, errors.New("the agy CLI is not on the PATH") }
	if _, err := Models(context.Background()); err == nil {
		t.Error("no agy")
	}
}
