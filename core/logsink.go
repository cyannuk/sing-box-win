package core

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sagernet/sing-box/log"
)

// LogBuffer keeps the last lines of the core log. Readers poll it with
// Since, so the core never blocks on the UI. It implements log.PlatformEntryWriter.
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

// WriteMessage takes a line already formatted by the core. The core calls it
// only for writers without WriteLogEntry, so here it serves direct callers.
func (b *LogBuffer) WriteMessage(level log.Level, message string) {
	b.mu.Lock()
	if level > b.level {
		b.mu.Unlock()
		return
	}
	b.appendLocked(strings.TrimRight(message, "\r\n"))
	b.mu.Unlock()
}

// WriteLogEntry formats a core line without ANSI colors and with the local
// time of the event: "15:04:05 INFO [12 3ms] router: message"
// (log.PlatformEntryWriter).
func (b *LogBuffer) WriteLogEntry(entry log.PlatformEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if entry.Level > b.level {
		return
	}
	b.appendLocked(formatEntry(entry, time.Now()))
}

func formatEntry(entry log.PlatformEntry, now time.Time) string {
	var builder strings.Builder
	builder.Grow(len(entry.Tag) + len(entry.Message) + 40)
	builder.WriteString(entry.Time.Local().Format(TimestampLayout))
	builder.WriteByte(' ')
	builder.WriteString(strings.ToUpper(log.FormatLevel(entry.Level)))
	builder.WriteByte(' ')
	if entry.ConnectionID != 0 {
		builder.WriteByte('[')
		builder.WriteString(strconv.FormatUint(uint64(entry.ConnectionID), 10))
		builder.WriteByte(' ')
		builder.WriteString(log.FormatDuration(now.Sub(entry.ConnectionStart)))
		builder.WriteString("] ")
	}
	if entry.Tag != "" {
		builder.WriteString(entry.Tag)
		builder.WriteString(": ")
	}
	builder.WriteString(entry.Message)
	return builder.String()
}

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

var _ log.PlatformEntryWriter = (*LogBuffer)(nil)
