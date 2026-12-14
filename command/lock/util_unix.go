// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package lock

import (
	"os"
	"syscall"
)

// signalProcess sends the signal sig to the process p. The function uses the
// handle of the process and not its process ID. So it cannot send the
// signal to a different process after the child exits and the system gives
// its process ID to a new process.
func signalProcess(p *os.Process, sig syscall.Signal) error {
	return p.Signal(sig)
}
