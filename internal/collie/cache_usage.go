package collie

import "time"

// Cache-call monitoring feeds the Hub's session-level prompt-cache guard.
// Only Claude transcripts carry the distinction between uncached input,
// cache writes and cache reads that the guard needs.
const cacheEventLimit = 4096

type cacheCallEvent struct {
	Seq       int64  `json:"seq"`
	Session   string `json:"session"`
	Input     int64  `json:"input"`
	CacheRead int64  `json:"cache_read"`
}

// cacheCallHitRate follows the usage analysis: cache reads against the
// uncached input plus reads. Cache writes are deliberately excluded. A real
// reply with neither input nor reads (for example, only a cache write) has a
// 0% read hit rate; addEvent only records replies that carried some usage.
func cacheCallHitRate(input, cacheRead int64) float64 {
	total := input + cacheRead
	if total <= 0 {
		return 0
	}
	return float64(cacheRead) / float64(total)
}

// Duplicate transcript lines for the same message never reach this: addEvent
// calls it only for a new message id and while holding m.mu.
func (m *tokenMeter) recordCacheCallLocked(session string, at time.Time, input, cacheRead int64) {
	if session == "" || at.Before(m.cacheStart) {
		return
	}
	m.cacheSeq++
	m.cacheEvents = append(m.cacheEvents, cacheCallEvent{
		Seq: m.cacheSeq, Session: session, Input: input, CacheRead: cacheRead,
	})
	if len(m.cacheEvents) > cacheEventLimit {
		drop := len(m.cacheEvents) - cacheEventLimit
		copy(m.cacheEvents, m.cacheEvents[drop:])
		m.cacheEvents = m.cacheEvents[:cacheEventLimit]
	}
}
