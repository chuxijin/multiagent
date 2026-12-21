package service

import "testing"

func TestWindowsTaskNameForBinary(t *testing.T) {
	for _, tt := range []struct {
		binary string
		want   string
	}{
		{`C:\Users\Alice\Multiagent\mcg.exe`, "MCGGateway"},
		{`C:/Users/Alice/Multiagent/MCG.EXE`, "MCGGateway"},
		{"mcg.exe", "MCGGateway"},
		{`C:\Users\Alice\.local\bin\mgy.exe`, DefaultWindowsTaskName},
		{"gateway.test.exe", DefaultWindowsTaskName},
		{"", DefaultWindowsTaskName},
	} {
		t.Run(tt.binary, func(t *testing.T) {
			if got := WindowsTaskNameForBinary(tt.binary); got != tt.want {
				t.Fatalf("WindowsTaskNameForBinary(%q) = %q, want %q", tt.binary, got, tt.want)
			}
		})
	}
}
