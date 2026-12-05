package config

import "testing"

func score(v float64) *float64 { return &v }

// A classifier is named as it is written: `off` is the word, not YAML's
// false, and a name in quotes is the same name.
func TestLoad_TheClassifier(t *testing.T) {
	for written, want := range map[string]string{
		"":                              "judge",
		"guardrails: {}\n":              "judge",
		"guardrails: {injection: {}}\n": "judge",
		"guardrails: {injection: {classifier: off}}\n":                       "off",
		"guardrails: {injection: {classifier: \"off\"}}\n":                   "off",
		"guardrails: {injection: {classifier: judge}}\n":                     "judge",
		"guardrails: {injection: {classifier: qwen3guard-0.6b}}\n":           "qwen3guard-0.6b",
		"guardrails: {injection: {classifier: prompt-guard-2-86m}}\n":        "prompt-guard-2-86m",
		"guardrails:\n  injection:\n    classifier: off\n    threshold: 1\n": "off",
	} {
		cfg, err := Load(writeConfig(t, written))
		if err != nil {
			t.Fatalf("%q: %v", written, err)
		}
		if got := cfg.Guardrails.Injection.Classifier; got != want {
			t.Errorf("%q: the classifier is %q, want %q", written, got, want)
		}
	}
	cfg, err := Load(writeConfig(t, "guardrails: {injection: {threshold: 0.5}}\n"))
	if err != nil || cfg.Guardrails.Injection.BlockAt() != 0.5 || cfg.Guardrails.Injection.Classifier != "judge" {
		t.Errorf("a threshold alone: %+v, %v", cfg.Guardrails.Injection, err)
	}
	// A threshold that is written as 0 is kept as written, for Validate to
	// refuse: it is not taken for one left out.
	cfg, err = Load(writeConfig(t, "guardrails: {injection: {threshold: 0}}\n"))
	if err != nil || cfg.Guardrails.Injection.Threshold == nil || *cfg.Guardrails.Injection.Threshold != 0 {
		t.Errorf("a threshold of 0: %+v, %v", cfg.Guardrails.Injection, err)
	}
}
