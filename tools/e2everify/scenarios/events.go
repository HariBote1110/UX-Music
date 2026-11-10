package scenarios

import "strings"

// sseFrames returns the data payload of every complete record in a text/event-stream
// body, in order. Comment lines and fields other than data are ignored. A record
// dispatches at its blank line, so a trailing record without one is not returned.
// Multiple data lines of one record are joined with a newline, as the SSE format defines.
func sseFrames(body string) []string {
	var out, data []string
	hasData := false
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if line == "" {
			if hasData {
				out = append(out, strings.Join(data, "\n"))
			}
			data, hasData = nil, false
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value := line, ""
		if i := strings.Index(line, ":"); i >= 0 {
			field, value = line[:i], line[i+1:]
			value = strings.TrimPrefix(value, " ")
		}
		if field == "data" {
			data = append(data, value)
			hasData = true
		}
	}
	return out
}
