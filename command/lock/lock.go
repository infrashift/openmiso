// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package lock implements the `miso lock` command. The command holds a lock
// or a semaphore in the KV store while it runs a child process.
package lock

import (
	"errors"
	"flag"
	"fmt"
	"os"
	osexec "os/exec"
	"path"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hashicorp/cli"
	"github.com/infrashift/openmiso/agent"
	"github.com/infrashift/openmiso/agent/exec"
	"github.com/infrashift/openmiso/api"
	"github.com/infrashift/openmiso/command/flags"
)

const (
	// lockKillGracePeriod is the time between the SIGTERM and the SIGKILL
	// to the child. In this time, the child can clean up its state. A long
	// time increases the risk of a split brain, where more than one child
	// acts as the lock holder. The value agrees with the default lock delay
	// of 15 seconds. The value applies to locks only, not to semaphores.
	lockKillGracePeriod = 5 * time.Second

	// defaultMonitorRetry is the number of 500 errors that the lock monitor
	// accepts before it stops and the command loses the lock.
	defaultMonitorRetry = 3

	// defaultMonitorRetryTime is the amount of time to wait between
	// retries.
	defaultMonitorRetryTime = 1 * time.Second
)

// cmd is the `miso lock` command. It gets a lock or a semaphore and then
// runs a child process.
type cmd struct {
	UI    cli.Ui
	flags *flag.FlagSet
	http  *flags.HTTPFlags
	help  string

	ShutdownCh <-chan struct{}

	child     *os.Process
	childLock sync.Mutex
	verbose   bool

	// flags
	limit              int
	monitorRetry       int
	name               string
	passStdin          bool
	propagateChildCode bool
	shell              bool
	timeout            time.Duration

	// lu is the lock or the semaphore of the last run. The tests examine
	// its options.
	lu *lockUnlock
}

// New returns the `miso lock` command. The command stops when shutdownCh
// closes.
func New(ui cli.Ui, shutdownCh <-chan struct{}) *cmd {
	c := &cmd{UI: ui, ShutdownCh: shutdownCh}
	c.init()
	return c
}

func (c *cmd) init() {
	c.flags = flag.NewFlagSet("", flag.ContinueOnError)
	c.flags.BoolVar(&c.propagateChildCode, "child-exit-code", false,
		"Exit 2 if the child process exited with an error if this is true, "+
			"otherwise this doesn't propagate an error from the child. The "+
			"default value is false.")
	c.flags.IntVar(&c.limit, "n", 1,
		"Optional limit on the number of concurrent lock holders. The underlying "+
			"implementation switches from a lock to a semaphore when the value is "+
			"greater than 1. The default value is 1.")
	c.flags.IntVar(&c.monitorRetry, "monitor-retry", defaultMonitorRetry,
		"Number of times to retry if OpenMiso returns a 500 error while monitoring "+
			"the lock. This allows riding out brief periods of unavailability "+
			"without causing leader elections, but increases the amount of time "+
			"required to detect a lost lock in some cases. The default value is 3, "+
			"with a 1s wait between retries. Set this value to 0 to disable retries.")
	c.flags.StringVar(&c.name, "name", "",
		"Optional name to associate with the lock session. If not provided, one "+
			"is generated based on the provided child command.")
	c.flags.BoolVar(&c.passStdin, "pass-stdin", false,
		"Pass stdin to the child process.")
	c.flags.BoolVar(&c.shell, "shell", true,
		"Use a shell to run the command (can set a custom shell via the SHELL "+
			"environment variable).")
	c.flags.DurationVar(&c.timeout, "timeout", 0,
		"Maximum amount of time to wait to acquire the lock, specified as a "+
			"duration like \"1s\" or \"3h\". The default value is 0.")
	c.flags.BoolVar(&c.verbose, "verbose", false,
		"Enable verbose (debugging) output.")

	// Deprecations
	c.flags.DurationVar(&c.timeout, "try", 0,
		"DEPRECATED. Use -timeout instead.")

	c.http = &flags.HTTPFlags{}
	flags.Merge(c.flags, c.http.ClientFlags())
	flags.Merge(c.flags, c.http.ServerFlags())
	c.help = flags.Usage(help, c.flags)
}

// Run runs the command with the given arguments and returns the exit code.
func (c *cmd) Run(args []string) int {
	prefix, ok := c.parseArgs(args)
	if !ok {
		return 1
	}

	// Create and test the HTTP client
	client, err := c.http.APIClient()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error connecting to OpenMiso agent: %s", err))
		return 1
	}
	_, err = client.Agent().NodeName()
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error querying OpenMiso agent: %s", err))
		return 1
	}

	// Set up the lock or the semaphore. With a timeout, the command tries
	// one time only.
	oneshot := c.timeout > 0
	var lu *lockUnlock
	if c.limit == 1 {
		lu, err = c.setupLock(client, prefix, c.name, oneshot, c.timeout, c.monitorRetry)
	} else {
		lu, err = c.setupSemaphore(client, c.limit, prefix, c.name, oneshot, c.timeout, c.monitorRetry)
	}
	if err != nil {
		c.UI.Error(fmt.Sprintf("Lock setup failed: %s", err))
		return 1
	}
	c.lu = lu

	// Get the lock or the semaphore.
	if c.verbose {
		c.UI.Info("Attempting lock acquisition")
	}
	lockCh, err := lu.lockFn(c.ShutdownCh)
	if lockCh == nil {
		if err == nil {
			c.UI.Error("Shutdown triggered or timeout during lock acquisition")
		} else {
			c.UI.Error(fmt.Sprintf("Lock acquisition failed: %s", err))
		}
		return 1
	}

	childCode := c.holdLock(lockCh)
	return c.release(lu, childCode)
}

// parseArgs parses and checks the arguments. It returns the key prefix. It
// shows an error and returns false if an argument is not correct.
func (c *cmd) parseArgs(args []string) (string, bool) {
	if err := c.flags.Parse(args); err != nil {
		return "", false
	}

	// Check the limit
	if c.limit <= 0 {
		c.UI.Error("Lock holder limit must be positive")
		return "", false
	}

	// Make sure that the operator gives the prefix and the child command.
	extra := c.flags.Args()
	if len(extra) < 2 {
		c.UI.Error("Key prefix and child command must be specified")
		return "", false
	}
	prefix := strings.TrimPrefix(extra[0], "/")

	if c.timeout < 0 {
		c.UI.Error("Timeout must be positive")
		return "", false
	}

	// Make a session name if the operator gives no name.
	if c.name == "" {
		c.name = fmt.Sprintf("OpenMiso lock for '%s' at '%s'", strings.Join(extra[1:], " "), prefix)
	}

	// Check the retry parameter
	if c.monitorRetry < 0 {
		c.UI.Error("Number for 'monitor-retry' must be >= 0")
		return "", false
	}
	return prefix, true
}

// holdLock runs the child process while the command holds the lock. It
// returns 2 if the child process fails, else 0. It stops the child process
// if a shutdown occurs or if the command loses the lock.
func (c *cmd) holdLock(lockCh <-chan struct{}) int {
	// A shutdown can occur while the command gets the lock.
	select {
	case <-c.ShutdownCh:
		c.UI.Error("Shutdown triggered during lock acquisition")
		return 0
	default:
	}

	// Start the child process
	childErr := make(chan error, 1)
	go func() {
		childErr <- c.startChild(c.flags.Args()[1:], c.passStdin, c.shell)
	}()

	// Wait for a shutdown, for the end of the child or for the loss of the lock.
	select {
	case <-c.ShutdownCh:
		if c.verbose {
			c.UI.Info("Shutdown triggered, killing child")
		}
	case <-lockCh:
		if c.verbose {
			c.UI.Info("Lock lost, killing child")
		}
	case err := <-childErr:
		if c.verbose {
			c.UI.Info("Child terminated, releasing lock")
		}
		if err != nil {
			return 2
		}
		return 0
	}

	// Prevent the start of a new child. The command keeps this mutex until
	// it exits, so that startChild cannot start a child after this point.
	c.childLock.Lock()

	// Stop the child if it runs.
	c.killChild(childErr)
	return 0
}

// release releases the lock or the semaphore, and then removes it if no
// other holder uses it. It returns the exit code of the command.
func (c *cmd) release(lu *lockUnlock, childCode int) int {
	// Release the lock before the command exits.
	if err := lu.unlockFn(); err != nil {
		c.UI.Error(fmt.Sprintf("Lock release failed: %s", err))
		return 1
	}

	// Remove the lock if no other holder uses it.
	err := lu.cleanupFn()
	switch {
	case err != nil && !errors.Is(err, lu.inUseErr):
		c.UI.Error(fmt.Sprintf("Lock cleanup failed: %s", err))
		return 1
	case err != nil && c.verbose:
		c.UI.Info("Cleanup aborted, lock in use")
	case err == nil && c.verbose:
		c.UI.Info("Cleanup succeeded")
	}

	// Give the exit code of the child process if the operator asks for it.
	if c.propagateChildCode {
		return childCode
	}

	return 0
}

// setupLock sets up a lock at the key prefix with the API client. The session
// name is optional. If oneshot is true, the lock tries one time only and waits
// for the time wait. The retry parameter is the number of 500 errors that the
// lock monitor accepts before it stops.
func (c *cmd) setupLock(client *api.Client, prefix, name string,
	oneshot bool, wait time.Duration, retry int,
) (*lockUnlock, error) {
	// Use the DefaultSemaphoreKey extension. Then a lock and a semaphore at
	// the same prefix cause a conflict, and the command can tell the user.
	key := path.Join(prefix, api.DefaultSemaphoreKey)
	if c.verbose {
		c.UI.Info(fmt.Sprintf("Setting up lock at path: %s", key))
	}
	opts := api.LockOptions{
		Key:              key,
		SessionName:      name,
		MonitorRetries:   retry,
		MonitorRetryTime: defaultMonitorRetryTime,
	}
	if oneshot {
		opts.LockTryOnce = true
		opts.LockWaitTime = wait
	}
	l, err := client.LockOpts(&opts)
	if err != nil {
		return nil, err
	}
	lu := &lockUnlock{
		lockFn:    l.Lock,
		unlockFn:  l.Unlock,
		cleanupFn: l.Destroy,
		inUseErr:  api.ErrLockInUse,
		rawOpts:   &opts,
	}
	return lu, nil
}

// setupSemaphore sets up a semaphore at the key prefix with the API client.
// The limit is the maximum number of holders. The session name is optional.
// If oneshot is true, the semaphore tries one time only and waits for the time
// wait. The retry parameter is the number of 500 errors that the monitor
// accepts before it stops.
func (c *cmd) setupSemaphore(client *api.Client, limit int, prefix, name string,
	oneshot bool, wait time.Duration, retry int,
) (*lockUnlock, error) {
	if c.verbose {
		c.UI.Info(fmt.Sprintf("Setting up semaphore (limit %d) at prefix: %s", limit, prefix))
	}
	opts := api.SemaphoreOptions{
		Prefix:           prefix,
		Limit:            limit,
		SessionName:      name,
		MonitorRetries:   retry,
		MonitorRetryTime: defaultMonitorRetryTime,
	}
	if oneshot {
		opts.SemaphoreTryOnce = true
		opts.SemaphoreWaitTime = wait
	}
	s, err := client.SemaphoreOpts(&opts)
	if err != nil {
		return nil, err
	}
	lu := &lockUnlock{
		lockFn:    s.Acquire,
		unlockFn:  s.Release,
		cleanupFn: s.Destroy,
		inUseErr:  api.ErrSemaphoreInUse,
		rawOpts:   &opts,
	}
	return lu, nil
}

// startChild starts the child process and waits for its end. It returns the
// error of the child process.
func (c *cmd) startChild(args []string, passStdin, shell bool) error {
	if c.verbose {
		c.UI.Info("Starting handler")
	}

	// Create the command
	var cmd *osexec.Cmd
	var err error
	if !shell {
		cmd, err = exec.Subprocess(args)
	} else {
		cmd, err = exec.Script(strings.Join(args, " "))
	}
	if err != nil {
		c.UI.Error(fmt.Sprintf("Error executing handler: %s", err))
		return err
	}

	// Setup the command streams
	cmd.Env = append(os.Environ(),
		"MISO_LOCK_HELD=true",
	)
	if passStdin {
		if c.verbose {
			c.UI.Info("Stdin passed to handler process")
		}
		cmd.Stdin = os.Stdin
	} else {
		cmd.Stdin = nil
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Start the child process
	c.childLock.Lock()
	if err := cmd.Start(); err != nil {
		c.UI.Error(fmt.Sprintf("Error starting handler: %s", err))
		c.childLock.Unlock()
		return err
	}

	// Send the signals of the command to the child.
	doneCh := make(chan struct{})
	defer close(doneCh)
	logFn := func(err error) {
		c.UI.Error(fmt.Sprintf("Warning, could not forward signal: %s", err))
	}
	agent.ForwardSignals(cmd, logFn, doneCh)

	// Setup the child info
	c.child = cmd.Process
	c.childLock.Unlock()

	// Wait for the child process
	if err := cmd.Wait(); err != nil {
		c.UI.Error(fmt.Sprintf("Error running handler: %s", err))
		return err
	}
	return nil
}

// killChild stops the child process. First it sends SIGTERM, so that the
// child can clean up. If the child does not stop in the grace period, it
// sends SIGKILL. On Windows, the first signal is always SIGKILL. The function
// shows an error if it cannot send a signal.
func (c *cmd) killChild(childErr <-chan error) {
	// Get the child process
	child := c.child

	// If the child process did not start, there is nothing to stop.
	if child == nil {
		if c.verbose {
			c.UI.Info("No child process to kill")
		}
		return
	}

	// First, ask the child to stop.
	if c.verbose {
		c.UI.Info(fmt.Sprintf("Terminating child pid %d", child.Pid))
	}
	if err := signalProcess(child, syscall.SIGTERM); err != nil {
		c.UI.Error(fmt.Sprintf("Failed to terminate %d: %v", child.Pid, err))
		return
	}

	if c.waitChild(childErr) {
		return
	}

	// Send a final SIGKILL
	if c.verbose {
		c.UI.Info(fmt.Sprintf("Killing child pid %d", child.Pid))
	}
	if err := signalProcess(child, syscall.SIGKILL); err != nil {
		c.UI.Error(fmt.Sprintf("Failed to kill %d: %v", child.Pid, err))
	}
}

// waitChild waits for the end of the child process for the grace period. It
// returns true if the child process stops in the grace period.
func (c *cmd) waitChild(childErr <-chan error) bool {
	timer := time.NewTimer(lockKillGracePeriod)
	defer timer.Stop()

	select {
	case <-childErr: //nolint:errcheck // startChild already shows the error of the child. semscope: allow(NASA-P10-07) startChild already shows the error of the child.
		if c.verbose {
			c.UI.Info("Child terminated")
		}
		return true
	case <-timer.C:
		if c.verbose {
			c.UI.Info(fmt.Sprintf("Child did not exit after grace period of %v",
				lockKillGracePeriod))
		}
		return false
	}
}

// Synopsis returns a short description of the command.
func (c *cmd) Synopsis() string {
	return synopsis
}

// Help returns the help text of the command.
func (c *cmd) Help() string {
	return c.help
}

// lockUnlock hides the differences of a lock and a semaphore.
type lockUnlock struct {
	lockFn    func(<-chan struct{}) (<-chan struct{}, error) // semscope: allow(NASA-P10-09) the field holds the lock method of a lock or a semaphore.
	unlockFn  func() error                                   // semscope: allow(NASA-P10-09) the field holds the release method of a lock or a semaphore.
	cleanupFn func() error                                   // semscope: allow(NASA-P10-09) the field holds the destroy method of a lock or a semaphore.
	inUseErr  error
	rawOpts   any
}

const (
	synopsis = "Execute a command holding a lock"
	help     = `
Usage: miso lock [options] prefix child...

  Acquires a lock or semaphore at a given path, and invokes a child process
  when successful. The child process can assume the lock is held while it
  executes. If the lock is lost or communication is disrupted the child
  process will be sent a SIGTERM signal and given time to gracefully exit.
  After the grace period expires the process will be hard terminated.

  For OpenMiso agents on Windows, the child process is always hard terminated
  with a SIGKILL, since Windows has no POSIX compatible notion for SIGTERM.

  When -n=1, only a single lock holder or leader exists providing mutual
  exclusion. Setting a higher value switches to a semaphore allowing multiple
  holders to coordinate.

  The prefix provided must have write privileges.
`
)
