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

// Moderation is on where the project names where its product's content is,
// and holds a change only where the project says block; what is not named
// is the milder action, and the default reader of personal data.
func TestLoad_Moderation(t *testing.T) {
	cfg, err := Load(writeConfig(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.Guardrails.Moderation
	if m.On() || m.Holds() || m.Action != ModerationFlag || cfg.Guardrails.PersonalData.Reader != DefaultPersonalReader {
		t.Errorf("a project that names nothing: %+v, %+v", m, cfg.Guardrails.PersonalData)
	}
	for written, want := range map[string][2]bool{
		"guardrails: {moderation: {paths: [\"data/**\"]}}\n":                 {true, false},
		"guardrails: {moderation: {paths: [\"data/**\"], action: flag}}\n":   {true, false},
		"guardrails: {moderation: {paths: [\"data/**\"], action: block}}\n":  {true, true},
		"guardrails: {moderation: {action: block}}\n":                        {false, true},
		"guardrails: {moderation: {paths: [\"\", \"  \"], action: block}}\n": {false, true},
		"guardrails: {moderation: {paths: [\" \", \"a/*.csv\"]}}\n":          {true, false},
	} {
		cfg, err := Load(writeConfig(t, written))
		if err != nil {
			t.Fatalf("%q: %v", written, err)
		}
		if m := cfg.Guardrails.Moderation; m.On() != want[0] || m.Holds() != want[1] {
			t.Errorf("%q: on %v, holds %v", written, m.On(), m.Holds())
		}
	}
	// The reader is named as it is written: `off` is the word.
	for written, want := range map[string]string{
		"guardrails: {personal_data: {reader: judge}}\n": "judge",
		"guardrails: {personal_data: {reader: off}}\n":   "off",
		"guardrails: {personal_data: {}}\n":              DefaultPersonalReader,
	} {
		cfg, err := Load(writeConfig(t, written))
		if err != nil || cfg.Guardrails.PersonalData.Reader != want {
			t.Errorf("%q: the reader is %q, %v", written, cfg.Guardrails.PersonalData.Reader, err)
		}
	}
	if DefaultPersonalReader != PersonalReaderOff && DefaultPersonalReader != PersonalReaderJudge {
		t.Errorf("the default reader is none of the readers: %q", DefaultPersonalReader)
	}
}
