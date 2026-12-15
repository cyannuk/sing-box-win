package core

import (
	"reflect"
	"testing"

	"github.com/sagernet/sing-box/log"
)

func TestLogBuffer(t *testing.T) {
	b := NewLogBuffer(3)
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
