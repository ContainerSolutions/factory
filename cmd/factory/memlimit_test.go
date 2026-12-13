package main

import (
	"io/fs"
	"testing"
)

// TestMemoryLimit: serve's soft memory limit is 75% of the cgroup's limit when there is one,
// else of the host's memory; GOMEMLIMIT wins, and with nothing to go on there is none.
func TestMemoryLimit(t *testing.T) {
	const gib = 1 << 30
	meminfo := "MemTotal:         931852 kB\nMemFree:          123456 kB\n"
	for _, tc := range []struct {
		name      string
		env       string
		files     map[string]string
		wantLimit int64
		wantFrom  string
		wantOK    bool
	}{
		{name: "cgroup v2", files: map[string]string{cgroupV2Max: "2147483648\n", procMeminfo: meminfo}, wantLimit: 2 * gib * 3 / 4, wantFrom: "cgroup", wantOK: true},
		{name: "cgroup v2 without a limit: the host", files: map[string]string{cgroupV2Max: "max\n", procMeminfo: meminfo}, wantLimit: 931852 << 10 * 3 / 4, wantFrom: "host", wantOK: true},
		{name: "cgroup v1", files: map[string]string{cgroupV1Limit: "1073741824\n", procMeminfo: meminfo}, wantLimit: gib * 3 / 4, wantFrom: "cgroup", wantOK: true},
		{name: "cgroup v1 unlimited: the host", files: map[string]string{cgroupV1Limit: "9223372036854771712\n", procMeminfo: meminfo}, wantLimit: 931852 << 10 * 3 / 4, wantFrom: "host", wantOK: true},
		{name: "GOMEMLIMIT wins", env: "600MiB", files: map[string]string{cgroupV2Max: "2147483648\n"}, wantFrom: "GOMEMLIMIT"},
		{name: "nothing to go on", files: map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(k string) string {
				if k == "GOMEMLIMIT" {
					return tc.env
				}
				return ""
			}
			readFile := func(name string) ([]byte, error) {
				if v, ok := tc.files[name]; ok {
					return []byte(v), nil
				}
				return nil, fs.ErrNotExist
			}
			limit, _, from, ok := memoryLimit(getenv, readFile)
			if limit != tc.wantLimit || from != tc.wantFrom || ok != tc.wantOK {
				t.Fatalf("memoryLimit = %d, %q, %v; want %d, %q, %v", limit, from, ok, tc.wantLimit, tc.wantFrom, tc.wantOK)
			}
		})
	}
}
