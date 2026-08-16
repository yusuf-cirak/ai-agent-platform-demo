package ws

import "strconv"

// formatSSE builds one SSE message. A data frame carries id:<seq> so EventSource's
// Last-Event-ID reconnect resumes at the next unseen seq. A named event (e.g.
// "control") carries no id, so control chatter never moves the resume cursor.
func formatSSE(seq int64, event string, data []byte) string {
	b := make([]byte, 0, len(data)+32)
	if event != "" {
		b = append(b, "event: "...)
		b = append(b, event...)
		b = append(b, '\n')
	} else {
		b = append(b, "id: "...)
		b = append(b, strconv.FormatInt(seq, 10)...)
		b = append(b, '\n')
	}
	b = append(b, "data: "...)
	b = append(b, data...)
	b = append(b, '\n', '\n')
	return string(b)
}
