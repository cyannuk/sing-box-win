package core

import (
	"context"
	"regexp"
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
	stamp := regexp.MustCompile(`^\d{2}:\d{2}:\d{2} (TRACE|DEBUG|INFO|WARN|ERROR|FATAL|PANIC) `)
	for _, line := range lines {
		if strings.Contains(line, "\x1b") {
			t.Fatalf("ANSI code in %q", line)
		}
		if !stamp.MatchString(line) {
			t.Fatalf("no local time prefix in %q", line)
		}
	}
}
