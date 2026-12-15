package core

import (
	"strings"
	"sync"
	"time"

	"github.com/sagernet/sing-box/log"
)

// LogBuffer keeps the last lines of the core log. Readers poll it with
// Since, so the core never blocks on the UI. It implements log.PlatformWriter.
type LogBuffer struct {
	mu    sync.Mutex
	lines []string
	start int
	count int
	total uint64 // lines ever appended
	level log.Level
	now   func() time.Time // clock for application lines; nil disables stamps
}

// TimestampLayout is the local-time prefix of every log line.
const TimestampLayout = "15:04:05"

func NewLogBuffer(capacity int) *LogBuffer {
	return &LogBuffer{lines: make([]string, capacity), level: log.LevelInfo, now: time.Now}
}

// SetLevel sets the most verbose level kept in the buffer.
func (b *LogBuffer) SetLevel(level log.Level) {
	b.mu.Lock()
	b.level = level
	b.mu.Unlock()
}

func (b *LogBuffer) WriteMessage(level log.Level, message string) {
	b.mu.Lock()
	if level > b.level {
		b.mu.Unlock()
		return
	}
	b.appendLocked(strings.TrimRight(message, "\r\n"))
	b.mu.Unlock()
}

// DisableColors makes the core format lines for the buffer without ANSI
// colors (log.PlatformColorWriter).
func (b *LogBuffer) DisableColors() bool { return true }

// TimestampFormat makes the core prefix lines for the buffer with the local
// time of the event (log.PlatformTimestampWriter).
func (b *LogBuffer) TimestampFormat() string { return TimestampLayout }

// Append adds an application (non-core) line, stamped like core lines.
func (b *LogBuffer) Append(line string) {
	if b.now != nil {
		line = b.now().Format(TimestampLayout) + " " + line
	}
	b.mu.Lock()
	b.appendLocked(line)
	b.mu.Unlock()
}

func (b *LogBuffer) appendLocked(line string) {
	b.total++
	capacity := len(b.lines)
	if b.count < capacity {
		b.lines[(b.start+b.count)%capacity] = line
		b.count++
		return
	}
	b.lines[b.start] = line
	b.start = (b.start + 1) % capacity
}

// Since returns the lines appended after sequence number seq (all buffered
// lines if some were already dropped) and the sequence number to pass next
// time. reset is true when lines between seq and the result were lost.
func (b *LogBuffer) Since(seq uint64) (lines []string, next uint64, reset bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if seq > b.total { // the buffer was cleared
		seq = 0
		reset = true
	}
	missing := b.total - seq
	if missing > uint64(b.count) {
		missing = uint64(b.count)
		reset = true
	}
	lines = make([]string, missing)
	first := b.count - int(missing)
	for i := range lines {
		lines[i] = b.lines[(b.start+first+i)%len(b.lines)]
	}
	return lines, b.total, reset
}

func (b *LogBuffer) Clear() {
	b.mu.Lock()
	b.start, b.count, b.total = 0, 0, 0
	b.mu.Unlock()
}

var (
	_ log.PlatformColorWriter     = (*LogBuffer)(nil)
	_ log.PlatformTimestampWriter = (*LogBuffer)(nil)
)
