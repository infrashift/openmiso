// SPDX-License-Identifier: MPL-2.0

package assert

import "testing"

func TestThat_True(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("a true condition must not panic, got %v", r)
		}
	}()
	That(true, "a true condition must not panic")
}

func TestThat_False(t *testing.T) {
	defer func() {
		r := recover()
		if r != "openmiso: assertion failed: value must be set" {
			t.Fatalf("got panic value %v", r)
		}
	}()
	That(false, "value must be set")
	t.Fatal("That must panic on a false condition")
}
