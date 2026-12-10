// SPDX-License-Identifier: MPL-2.0

// Package assert checks runtime invariants for NASA Power of 10 rule 5.
//
// Use That only for a condition that the program controls. Examples are a
// value that the program sets, a loop limit, a constant and a result of a
// function of the program. Return an error for data from users, files, the
// network or other tools.
package assert

// That panics with msg when cond is false.
func That(cond bool, msg string) {
	if !cond {
		panic("openmiso: assertion failed: " + msg)
	}
}
