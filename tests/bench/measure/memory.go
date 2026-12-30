//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// processMemory reads one field, such as VmRSS, of a file below /proc/PID.
func processMemory(pid int, file, field string) (int64, error) {
	name := fmt.Sprintf("/proc/%d/%s", pid, file)
	data, err := os.ReadFile(name)
	if err != nil {
		return 0, err
	}
	value, err := memoryField(string(data), field)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	return value, nil
}

// memoryField returns the bytes of a line such as "VmRSS:	    1234 kB". A
// process that has ended has no such line.
func memoryField(text, field string) (int64, error) {
	for line := range strings.Lines(text) {
		value, found := strings.CutPrefix(line, field+":")
		if !found {
			continue
		}
		parts := strings.Fields(value)
		if len(parts) != 2 || parts[1] != "kB" {
			return 0, fmt.Errorf("cannot read %q", line)
		}
		kib, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || kib <= 0 {
			return 0, fmt.Errorf("cannot read %q", line)
		}
		return kib * 1024, nil
	}
	return 0, fmt.Errorf("no field %s", field)
}

const (
	settleInterval = 100 * time.Millisecond
	settleSamples  = 5
)

// settle waits until the last samples differ by at most 1 percent and returns
// the last one.
func settle(ctx context.Context, limit time.Duration, read func() (int64, error)) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	ticker := time.NewTicker(settleInterval)
	defer ticker.Stop()
	var samples []int64
	for {
		value, err := read()
		if err != nil {
			return 0, err
		}
		samples = append(samples, value)
		if len(samples) > settleSamples {
			samples = samples[1:]
		}
		low, high := slices.Min(samples), slices.Max(samples)
		if len(samples) == settleSamples && (high-low)*100 <= high {
			return value, nil
		}
		select {
		case <-ctx.Done():
			return 0, errors.Join(errors.New("the RSS does not become stable"), ctx.Err())
		case <-ticker.C:
		}
	}
}
