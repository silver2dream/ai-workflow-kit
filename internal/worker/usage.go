package worker

// LogUsage holds LLM token/cost usage parsed from a worker log.
//
// Numbers are best-effort: they reflect the LAST usage report seen in the
// log, which is exact for backends that emit one final report (claude JSON
// output) and a lower bound for backends that emit cumulative per-turn
// reports. Backends that log plain text (claude --print) yield zeros.
type LogUsage struct {
	TokensIn  int64
	TokensOut int64
	CostUSD   float64
}

// Add adds another log's usage: the attempts of one dispatch, each in its
// own log.
func (u *LogUsage) Add(o LogUsage) {
	u.TokensIn += o.TokensIn
	u.TokensOut += o.TokensOut
	u.CostUSD += o.CostUSD
}
