package worker

// DefaultMaxRetries is how often the Worker of a ticket may fail before the
// ticket needs a person, unless the dispatch is told otherwise. It counts
// dispatches, not the tries within one (escalation.retry_count).
const DefaultMaxRetries = 3
