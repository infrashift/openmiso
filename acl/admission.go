// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"errors"
	"fmt"

	"github.com/infrashift/openmiso/internal/admission"
)

const (
	// AdmissionMandatory refuses a write that does not agree with the
	// constraint. It is the default.
	AdmissionMandatory = "mandatory"
	// AdmissionAdvisory permits the write and writes a warning to the log.
	AdmissionAdvisory = "advisory"
)

// Admission is the admission policy of a key rule (ADR-0030). The rule gives
// write access only to a value that agrees with the constraint.
type Admission struct {
	// Constraint is the CUE text.
	Constraint string
	// Enforcement is mandatory or advisory. An empty value is mandatory.
	Enforcement string

	compiled *admission.Constraint
}

// KVWrite is the data of a write to the KV store. It goes to KeyWrite in the
// AuthorizerContext, and KeyWrite sets Refused and Warnings.
type KVWrite struct {
	admission.Write

	// Refused is the reason why a mandatory admission policy refused the write.
	Refused error
	// Warnings are the results of the advisory admission policies.
	Warnings []error
}

// compile checks the admission policy of a key rule with the access level.
func (a *Admission) compile(access string) error {
	if access != PolicyWrite {
		return errors.New("an admission policy is only for a key rule with write")
	}
	if a.Enforcement != "" && a.Enforcement != AdmissionMandatory && a.Enforcement != AdmissionAdvisory {
		return fmt.Errorf("the enforcement %q is not %q or %q", a.Enforcement, AdmissionMandatory, AdmissionAdvisory)
	}
	compiled, err := admission.Compile(a.Constraint)
	if err != nil {
		return err
	}
	a.compiled = compiled
	return nil
}

// admit checks the write against the admission policy. It gives false if the
// policy refuses the write.
func (a *Admission) admit(write *KVWrite) bool {
	err := errors.New("the admission policy is not compiled")
	if a.compiled != nil {
		err = a.compiled.Check(&write.Write)
	}
	if err == nil {
		return true
	}
	if a.Enforcement == AdmissionAdvisory {
		write.Warnings = append(write.Warnings, err)
		return true
	}
	write.Refused = err
	return false
}

// mergeKeyRules merges the rules as mergeRules does. But two write rules for one
// name keep the admission policies of both. If not, the order of the policies
// of a token selects the admission policy. It does not change a rule,
// because other tokens use the same rule.
func mergeKeyRules(dst map[string]*KeyRule, rules []*KeyRule) {
	for _, r := range rules {
		existing, found := dst[r.Prefix]
		// takesPrecedenceOver can be true for two equal levels, so compare the
		// levels first.
		switch {
		case found && r.Policy == existing.Policy:
			if len(r.Admissions) == 0 {
				continue
			}
		case !found || takesPrecedenceOver(r.Policy, existing.Policy):
			dst[r.Prefix] = r
			continue
		default:
			continue
		}
		merged := *existing
		merged.Admissions = make([]*Admission, 0, len(existing.Admissions)+len(r.Admissions))
		merged.Admissions = append(append(merged.Admissions, existing.Admissions...), r.Admissions...)
		dst[r.Prefix] = &merged
	}
}
