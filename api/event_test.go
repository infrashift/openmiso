// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"testing"

	"github.com/infrashift/openmiso/sdk/testutil/retry"
)

func TestAPI_EventFireList(t *testing.T) {
	t.Parallel()
	c, _ := makeClient(t)

	event := c.Event()

	params := &UserEvent{Name: "foo"}
	id, meta, err := event.Fire(params, nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	if meta.RequestTime == 0 {
		t.Fatalf("bad: %v", meta)
	}

	if id == "" {
		t.Fatalf("invalid: %v", id)
	}

	var events []*UserEvent
	var qm *QueryMeta

	retry.Run(t, func(r *retry.R) {
		events, qm, err = event.List("", nil)
		if err != nil {
			r.Fatalf("err: %v", err)
		}
		if len(events) == 0 {
			r.Fatal(err)
		}
	})

	if events[len(events)-1].ID != id {
		t.Fatalf("bad: %#v", events)
	}

	if qm.LastIndex != event.IDToIndex(id) {
		t.Fatalf("Bad: %#v", qm)
	}
}

func TestAPI_EventIDToIndex(t *testing.T) {
	t.Parallel()
	var event Event

	// A valid ID gives the XOR of the two 64-bit halves.
	got := event.IDToIndex("00000000-0000-0001-0000-000000000004")
	if got != 1^4 {
		t.Fatalf("bad: %d", got)
	}

	// An ID that is not a UUID gives 0 and does not panic.
	for _, id := range []string{"", "short", "zzzzzzzz-zzzz-zzzz-zzzz-zzzzzzzzzzzz"} {
		if got := event.IDToIndex(id); got != 0 {
			t.Fatalf("bad: %q gives %d", id, got)
		}
	}
}
