package core

import (
	"reflect"
	"testing"
	"time"

	"github.com/sagernet/sing-box/log"
)

func TestLogBuffer(t *testing.T) {
	b := NewLogBuffer(3)
	b.now = nil // compare lines without timestamps
	b.WriteMessage(log.LevelDebug, "dropped by level")
	b.Append("a")
	b.WriteMessage(log.LevelInfo, "b\n")
	lines, seq, reset := b.Since(0)
	if !reflect.DeepEqual(lines, []string{"a", "b"}) || seq != 2 || reset {
		t.Fatalf("got %v %d %v", lines, seq, reset)
	}
	b.Append("c")
	b.Append("d")
	b.Append("e")
	lines, seq, reset = b.Since(seq)
	if !reflect.DeepEqual(lines, []string{"c", "d", "e"}) || seq != 5 || reset {
		t.Fatalf("got %v %d %v", lines, seq, reset)
	}
	b.Append("f")
	b.Append("g")
	lines, _, reset = b.Since(2)
	if !reflect.DeepEqual(lines, []string{"e", "f", "g"}) || !reset {
		t.Fatalf("got %v %v", lines, reset)
	}
	b.Clear()
	b.Append("h")
	lines, _, reset = b.Since(7)
	if !reflect.DeepEqual(lines, []string{"h"}) || !reset {
		t.Fatalf("got %v %v", lines, reset)
	}
}

func TestAppendTimestamp(t *testing.T) {
	b := NewLogBuffer(2)
	b.now = func() time.Time { return time.Date(2026, 12, 15, 14, 3, 27, 0, time.Local) }
	b.Append("[app] started")
	if lines, _, _ := b.Since(0); lines[0] != "14:03:27 [app] started" {
		t.Fatalf("%q", lines)
	}
}

func TestWriteLogEntry(t *testing.T) {
	b := NewLogBuffer(4)
	at := time.Date(2026, 12, 21, 9, 5, 7, 0, time.Local)
	b.WriteLogEntry(log.PlatformEntry{Time: at, Level: log.LevelDebug, Message: "dropped by level"})
	b.WriteLogEntry(log.PlatformEntry{Time: at, Level: log.LevelInfo, Message: "plain"})
	b.WriteLogEntry(log.PlatformEntry{Time: at, Level: log.LevelWarn, Tag: "router", Message: "tagged"})
	lines, _, _ := b.Since(0)
	want := []string{"09:05:07 INFO plain", "09:05:07 WARN router: tagged"}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("got %q", lines)
	}
	line := formatEntry(log.PlatformEntry{
		Time: at, Level: log.LevelError, Tag: "outbound/vless[x]", Message: "eof",
		ConnectionID: 42, ConnectionStart: at,
	}, at.Add(15*time.Millisecond))
	if line != "09:05:07 ERROR [42 15ms] outbound/vless[x]: eof" {
		t.Fatalf("%q", line)
	}
}
