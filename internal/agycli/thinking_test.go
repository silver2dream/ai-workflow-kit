package agycli

import "testing"

// agy says what each answering step thought: those of the run, added up.
// The lines are of a run measured on agy 1.5.29 (5.2b), the conversation's
// id taken out.
func TestThinking(t *testing.T) {
	stdout := `{"event":"init","init":{}}
{"event":"step_update","step_update":{"step_index":0,"state":"DONE","step_type":"user_input"}}
{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"The magic nu"}}
{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"\n","duration_seconds":7.2327277,"usage":{"input_tokens":20939,"output_tokens":383,"thinking_tokens":339,"cache_read_tokens":0,"total_tokens":21322}}}
{"event":"step_update","step_update":{"step_index":2,"state":"DONE","step_type":"user_input","duration_seconds":0}}
{"event":"step_update","step_update":{"step_index":3,"state":"DONE","step_type":"agent_response","text_delta":"\n","duration_seconds":7.5210733,"usage":{"input_tokens":2542,"output_tokens":308,"thinking_tokens":226,"cache_read_tokens":18882,"total_tokens":2850}}}
{"event":"result","result":{"status":"SUCCESS","response":"4711","usage":{"input_tokens":23481,"output_tokens":691}}}
`
	if n, ok := Thinking([]byte(stdout)); !ok || n != 565 {
		t.Errorf("thinking %d, %v; want 565", n, ok)
	}
	if _, ok := Thinking([]byte(`{"event":"result","result":{"status":"SUCCESS"}}`)); ok {
		t.Error("a run whose steps say nothing of thinking")
	}
}
