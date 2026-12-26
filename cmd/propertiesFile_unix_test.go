//go:build unix

package cmd

// T-1008's cells that need unix (task CPROP-21, design CPROP-10 round 4, F-2 and F-3): a FIFO with no
// writer, a FIFO swapped in after the type check, and a file that grows after it.

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// readWithin runs readPropertiesFile in a goroutine and fails on the deadline rather than hanging.
func readWithin(t *testing.T, p string) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := readPropertiesFile(p)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("readPropertiesFile(%s) did not return within 5 s", p)
		return nil
	}
}

func TestSetPropsReadFileFifo(t *testing.T) {
	notRegular := "--propertiesfile is not a regular file; nothing was sent"
	dir := t.TempDir()

	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := refusalLine(readWithin(t, fifo)); got != notRegular {
		t.Errorf("FIFO: %q", got)
	}

	// F-3: the regular file found at step 1 is replaced by a FIFO before the open
	swapped := filepath.Join(dir, "swapped.json")
	if err := os.WriteFile(swapped, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { propsFileAfterStat = nil })
	propsFileAfterStat = func(p string) {
		if err := os.Remove(p); err != nil {
			t.Error(err)
		}
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Error(err)
		}
	}
	if got := refusalLine(readWithin(t, swapped)); got != notRegular {
		t.Errorf("swapped FIFO: %q", got)
	}

	// the read bound: 10 bytes at step 1, 2 MiB at the read
	grown := filepath.Join(dir, "grown.json")
	if err := os.WriteFile(grown, []byte("[]        "), 0o600); err != nil {
		t.Fatal(err)
	}
	propsFileAfterStat = func(p string) {
		if err := os.WriteFile(p, append([]byte("[]"), bytes.Repeat([]byte(" "), 2097152)...), 0o600); err != nil {
			t.Error(err)
		}
	}
	if got := refusalLine(readWithin(t, grown)); got != "--propertiesfile is larger than 1 MiB; nothing was sent" {
		t.Errorf("grown file: %q", got)
	}
}
