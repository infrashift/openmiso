// SPDX-License-Identifier: MPL-2.0

package acl

import (
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/infrashift/openmiso/api"
)

// ParseTemplateVariable sets the variable of a "<variable>:<value>" flag value in
// vars. The name of the variable is not case-sensitive.
func ParseTemplateVariable(vars *api.ACLTemplatedPolicyVariables, raw string) error {
	name, value, ok := strings.Cut(raw, ":")
	switch {
	case !ok || value == "":
		return fmt.Errorf("malformed variable %q: the format is VARIABLE:VALUE", raw)
	case !strings.EqualFold(name, "name"):
		return fmt.Errorf("unknown variable %q: the only variable is \"name\"", name)
	case vars.Name != "":
		return errors.New("the variable \"name\" has two values")
	}
	vars.Name = value
	return nil
}

// ExtractTemplateVariables parses the values of a flag for the variables of one
// template. It returns nil if there are no values.
func ExtractTemplateVariables(raw []string) (*api.ACLTemplatedPolicyVariables, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	vars := &api.ACLTemplatedPolicyVariables{}
	for _, v := range raw {
		if err := ParseTemplateVariable(vars, v); err != nil {
			return nil, err
		}
	}
	return vars, nil
}

// TemplatedPolicyFlags has the values of the -templated-policy and
// -append-templated-policy flags. A -var flag gives a variable to the template
// of the last flag before it.
type TemplatedPolicyFlags struct {
	Policies []*api.ACLTemplatedPolicy
	Appended []*api.ACLTemplatedPolicy

	last *api.ACLTemplatedPolicy
}

// AddFlags adds the flags -templated-policy and -var to fs. The text owner is
// "token" or "role".
func (f *TemplatedPolicyFlags) AddFlags(fs *flag.FlagSet, owner string) {
	fs.Var(&templatedPolicyValue{flags: f, list: &f.Policies}, "templated-policy", "Name of a "+
		"templated policy to use for this "+owner+". May be specified multiple times. Use "+
		"the -var flag after it to specify a variable of the templated policy")
	fs.Var(&templateVariableValue{flags: f}, "var", "Variable of the templated policy "+
		"that comes before this flag. Format is VARIABLE:VALUE, for example name:api")
}

// AddAppendFlag adds the flag -append-templated-policy to fs.
func (f *TemplatedPolicyFlags) AddAppendFlag(fs *flag.FlagSet, owner string) {
	fs.Var(&templatedPolicyValue{flags: f, list: &f.Appended}, "append-templated-policy", "Name of a "+
		"templated policy to add to this "+owner+". The "+owner+" retains existing templated "+
		"policies. May be specified multiple times")
}

// Apply gives the templated policies for an object that has current. The
// -templated-policy flags replace the current ones.
func (f *TemplatedPolicyFlags) Apply(current []*api.ACLTemplatedPolicy) ([]*api.ACLTemplatedPolicy, error) {
	if len(f.Policies) > 0 && len(f.Appended) > 0 {
		return nil, errors.New("Cannot combine the use of templated-policy flag with append-templated-policy. " + //nolint:staticcheck // ST1005: the command writes this text as its error line.
			"To set or overwrite existing templated policies, use -templated-policy. " +
			"To append to existing templated policies, use -append-templated-policy.")
	}
	if len(f.Policies) > 0 {
		return f.Policies, nil
	}
	return append(current, f.Appended...), nil
}

// templatedPolicyValue is the flag.Value of a flag with the name of a template.
type templatedPolicyValue struct {
	flags *TemplatedPolicyFlags
	list  *[]*api.ACLTemplatedPolicy
}

// String returns the names of the templates.
func (v *templatedPolicyValue) String() string {
	if v.list == nil {
		return ""
	}
	names := make([]string, 0, len(*v.list))
	for _, p := range *v.list {
		names = append(names, p.TemplateName)
	}
	return strings.Join(names, ",")
}

// Set adds a template.
func (v *templatedPolicyValue) Set(name string) error {
	if name == "" {
		return errors.New("the name of the templated policy is empty")
	}
	v.flags.last = &api.ACLTemplatedPolicy{TemplateName: name}
	*v.list = append(*v.list, v.flags.last)
	return nil
}

// templateVariableValue is the flag.Value of the -var flag.
type templateVariableValue struct {
	flags *TemplatedPolicyFlags
}

// String returns an empty text, because each variable belongs to a template.
func (v *templateVariableValue) String() string { return "" }

// Set gives a variable to the last template.
func (v *templateVariableValue) Set(raw string) error {
	last := v.flags.last
	if last == nil {
		return errors.New("a templated policy flag must come before the -var flag")
	}
	if last.TemplateVariables == nil {
		last.TemplateVariables = &api.ACLTemplatedPolicyVariables{}
	}
	return ParseTemplateVariable(last.TemplateVariables, raw)
}

// TemplatedPolicyText returns a templated policy as one line of text.
func TemplatedPolicyText(p *api.ACLTemplatedPolicy) string {
	if p.TemplateVariables == nil || p.TemplateVariables.Name == "" {
		return p.TemplateName
	}
	return fmt.Sprintf("%s (Name: %s)", p.TemplateName, p.TemplateVariables.Name)
}
