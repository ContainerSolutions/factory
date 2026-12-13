package main

import (
	"bufio"
	"bytes"
	"log/slog"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

// memoryLimitShare is the part of the memory available to serve that it sets as its soft
// memory limit (debug.SetMemoryLimit) when GOMEMLIMIT isn't set. The limit is soft: the GC
// works harder as the heap nears it, it doesn't fail allocations. A quarter is left for what
// the Go runtime doesn't count and the limit can't hold back: the kernel's page cache for the
// state's files (charged to a container's cgroup), the git and ssh processes the catalog
// source runs, and on a host without a cgroup limit, the other processes (the container
// runtime, the reverse proxy, the agents of the platform). At 90% a 1 GB host's dispatcher
// would be OOM-killed before its GC caught up; at 50% it would collect needlessly often.
const memoryLimitShare = 0.75

// The files the available memory is read from: the cgroup v2 and v1 limits (a container's
// own, under a private cgroup namespace), then the host's total.
const (
	cgroupV2Max   = "/sys/fs/cgroup/memory.max"
	cgroupV1Limit = "/sys/fs/cgroup/memory/memory.limit_in_bytes"
	procMeminfo   = "/proc/meminfo"
)

// cgroupUnlimited: cgroup v1 reports no limit as a number near the largest int64.
const cgroupUnlimited = 1 << 62

// availableMemory returns the memory serve may use: the cgroup's limit when it has one, else
// the host's total. from names the source; 0 when neither can be read (not Linux).
func availableMemory(readFile func(string) ([]byte, error)) (total uint64, from string) {
	if data, err := readFile(cgroupV2Max); err == nil {
		if v, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64); err == nil && v > 0 {
			return v, "cgroup"
		}
	}
	if data, err := readFile(cgroupV1Limit); err == nil {
		if v, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64); err == nil && v > 0 && v < cgroupUnlimited {
			return v, "cgroup"
		}
	}
	if data, err := readFile(procMeminfo); err == nil {
		sc := bufio.NewScanner(bytes.NewReader(data))
		for sc.Scan() {
			f := strings.Fields(sc.Text())
			if len(f) >= 2 && f[0] == "MemTotal:" {
				if kb, err := strconv.ParseUint(f[1], 10, 64); err == nil && kb > 0 {
					return kb << 10, "host"
				}
			}
		}
	}
	return 0, ""
}

// memoryLimit is the soft memory limit serve sets: memoryLimitShare of the available memory.
// ok is false when GOMEMLIMIT is set (the operator's, which the runtime already applied) or
// nothing says how much memory there is.
func memoryLimit(getenv func(string) string, readFile func(string) ([]byte, error)) (limit int64, available uint64, from string, ok bool) {
	if getenv("GOMEMLIMIT") != "" {
		return 0, 0, "GOMEMLIMIT", false
	}
	available, from = availableMemory(readFile)
	if available == 0 {
		return 0, 0, "", false
	}
	return int64(float64(available) * memoryLimitShare), available, from, true
}

// applyMemoryLimit sets serve's soft memory limit, unless GOMEMLIMIT already did, and logs it.
// It runs once per process, at the start of factory serve.
func applyMemoryLimit(getenv func(string) string, log *slog.Logger) {
	limit, available, from, ok := memoryLimit(getenv, os.ReadFile)
	switch {
	case from == "GOMEMLIMIT":
		log.Info("memory limit", "limitBytes", debug.SetMemoryLimit(-1), "source", "GOMEMLIMIT")
	case !ok:
		log.Warn("memory limit: none; no cgroup limit or host memory found (set GOMEMLIMIT)")
	default:
		debug.SetMemoryLimit(limit)
		log.Info("memory limit", "limitBytes", limit, "source", from, "availableBytes", available, "share", memoryLimitShare)
	}
}
