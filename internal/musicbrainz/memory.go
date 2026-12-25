package musicbrainz

import (
	"context"
	"encoding/json"
	"sync"
)

// Memory keeps successful answers and "not found" by request URL, so a job of
// many requests that failed can go on where it stopped. Searches and browses
// that found nothing are not kept: a server under load may answer them with an
// empty list. It is safe for concurrent use; the zero value is ready.
type Memory struct {
	mu sync.Mutex
	// answers are the raw JSON bodies; nil is "not found".
	answers map[string][]byte
}

type memoryKey struct{}

// Remember makes the requests of the returned context use m.
func Remember(ctx context.Context, m *Memory) context.Context {
	return context.WithValue(ctx, memoryKey{}, m)
}

// Len is the number of answers kept.
func (m *Memory) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.answers)
}

func (m *Memory) get(url string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	body, ok := m.answers[url]
	return body, ok
}

func (m *Memory) put(url string, body []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.answers == nil {
		m.answers = map[string][]byte{}
	}
	m.answers[url] = body
}

// nothingFound reports whether all lists of an answer are empty.
func nothingFound(body []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return false
	}
	lists := 0
	for _, v := range fields {
		var list []json.RawMessage
		if len(v) > 0 && v[0] == '[' && json.Unmarshal(v, &list) == nil {
			if len(list) > 0 {
				return false
			}
			lists++
		}
	}
	return lists > 0
}
