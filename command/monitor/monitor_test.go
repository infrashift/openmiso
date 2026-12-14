// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package monitor

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/agent"
	"github.com/stretchr/testify/require"
)

func TestMonitorCommand_exitsOnSignalBeforeLinesArrive(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a := agent.StartTestAgent(t, agent.TestAgent{})
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })

	shutdownCh := make(chan struct{})

	ui := cli.NewMockUi()
	c := New(ui, shutdownCh)
	// Show only the ERR logs. The agent writes no such logs in this test, so
	// the log stream stays empty for some time.
	args := []string{"-http-addr=" + a.HTTPAddr(), "-log-level=ERR"}

	// Use a buffer. The send on shutdownCh can make Run return before the test
	// gets to its select. Without a buffer, the test can then deadlock.
	exitCode := make(chan int, 1)

	// Run the monitor in a different goroutine. If it does not stop on the
	// signal of the test, the test stops it with a panic. So the test suite
	// does not hang without -timeout.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		wg.Done() // Tell the test that this goroutine started.
		exitCode <- c.Run(args)
	}()

	// Wait until that goroutine starts.
	wg.Wait()

	// Send a signal after a few milliseconds. Do not stop this goroutine.
	go func() {
		time.Sleep(5 * time.Millisecond)
		shutdownCh <- struct{}{}
	}()

	// Wait for one second, then panic. The monitor needs much less time for
	// the signal. The select is necessary, because the other goroutine can
	// stop early after an error. Then a send to the shutdownCh without a
	// buffer blocks for all time. The test uses no buffer, because the real
	// shutdownCh of the signals has no buffer. A buffer can hide faults.
	select {
	case ret := <-exitCode:
		if ret != 0 {
			t.Fatal("command returned with non-zero code")
		}
		// OK!
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for exit")
	}
}

func TestMonitorCommand_LogJSONValidFlag(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a := agent.StartTestAgent(t, agent.TestAgent{})
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })

	shutdownCh := make(chan struct{})

	ui := cli.NewMockUi()
	c := New(ui, shutdownCh)
	args := []string{"-http-addr=" + a.HTTPAddr(), "-log-json"}

	// Use a buffer. The send on shutdownCh can make Run return before the test
	// gets to its select. Without a buffer, the test can then deadlock.
	exitCode := make(chan int, 1)

	// Run the monitor in a different goroutine. If it does not stop on the
	// signal of the test, the test stops it with a panic. So the test suite
	// does not hang without -timeout.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		wg.Done() // Tell the test that this goroutine started.
		exitCode <- c.Run(args)
	}()

	// Wait until that goroutine starts.
	wg.Wait()

	// Send a signal after a few milliseconds. Do not stop this goroutine.
	go func() {
		time.Sleep(5 * time.Millisecond)
		shutdownCh <- struct{}{}
	}()

	// Wait for one second, then panic. The monitor needs much less time for
	// the signal. The select is necessary, because the other goroutine can
	// stop early after an error. Then a send to the shutdownCh without a
	// buffer blocks for all time. The test uses no buffer, because the real
	// shutdownCh of the signals has no buffer. A buffer can hide faults.
	select {
	case ret := <-exitCode:
		if ret != 0 {
			t.Fatal("command returned with non-zero code")
		}
		// OK!
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for exit")
	}
}

func TestMonitorCommand_LogJSONValidFormat(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a := agent.StartTestAgent(t, agent.TestAgent{})
	t.Cleanup(func() { require.NoError(t, a.Shutdown()) })

	shutdownCh := make(chan struct{})

	ui := cli.NewMockUi()
	c := New(ui, shutdownCh)
	args := []string{"-http-addr=" + a.HTTPAddr(), "-log-json"}

	// Use a buffer. The send on shutdownCh can make Run return before the test
	// gets to its select. Without a buffer, the test can then deadlock.
	exitCode := make(chan int, 1)

	// Run the monitor in a different goroutine. If it does not stop on the
	// signal of the test, the test stops it with a panic. So the test suite
	// does not hang without -timeout.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		wg.Done() // Tell the test that this goroutine started.
		exitCode <- c.Run(args)
	}()

	// Wait until that goroutine starts.
	wg.Wait()

	// Read the logs and try to json marshall it
	go func() {
		time.Sleep(1 * time.Second)
		outputs := ui.OutputWriter.String()
		for count, output := range strings.Split(outputs, "\n") {
			if output != "" && count > 0 {
				jsonLog := new(map[string]interface{})
				err := json.Unmarshal([]byte(output), jsonLog)
				if err != nil {
					exitCode <- -1
				}
				if len(*jsonLog) == 0 {
					exitCode <- 1
				}
			}
		}
		shutdownCh <- struct{}{}
	}()

	select {
	case ret := <-exitCode:
		if ret != 0 {
			t.Fatal("command returned with non-zero code")
		}
		// OK!
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for exit")
	}
}
