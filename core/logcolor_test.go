package core

import (
	"context"
	"strings"
	"testing"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/option"
)

func TestCoreLogWithoutColors(t *testing.T) {
	logs := NewLogBuffer(64)
	options, err := Parse([]byte(`{"log": {"level": "debug"}, "outbounds": [{"type": "direct", "tag": "direct"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	options.Log = &option.LogOptions{Level: "debug"}
	ctx, cancel := context.WithCancel(Context(context.Background()))
	defer cancel()
	instance, err := box.New(box.Options{Context: ctx, Options: options, PlatformLogWriter: logs})
	if err != nil {
		t.Fatal(err)
	}
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
	instance.Close()
	lines, _, _ := logs.Since(0)
	if len(lines) == 0 {
		t.Fatal("no core log lines")
	}
	for _, line := range lines {
		if strings.Contains(line, "\x1b") {
			t.Fatalf("ANSI code in %q", line)
		}
	}
}
