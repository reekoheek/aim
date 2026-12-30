package config

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/reekoheek/aim/pkg/process"
)

const escapedVariablePrefix = "$$"

var (
	variableReference = regexp.MustCompile(`\$?\$\{([^}]*)\}`)
	variableName      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

type variableLookup func(name string) (string, bool)

func serverVariables(port int) variableLookup {
	return func(name string) (string, bool) {
		switch name {
		case process.HostVariable:
			return process.DefaultHost, true
		case process.PortVariable:
			return strconv.Itoa(port), true
		}
		return os.LookupEnv(name)
	}
}

func (lookup variableLookup) overriddenBy(env map[string]string) variableLookup {
	return func(name string) (string, bool) {
		if value, ok := env[name]; ok {
			return value, true
		}
		return lookup(name)
	}
}

func (lookup variableLookup) expandArgs(args []string) ([]string, error) {
	expanded := make([]string, len(args))
	for i, arg := range args {
		value, err := lookup.expand(arg)
		if err != nil {
			return nil, fmt.Errorf("argument %q: %w", arg, err)
		}
		expanded[i] = value
	}
	return expanded, nil
}

func (lookup variableLookup) expandEnv(env map[string]string) (map[string]string, error) {
	expanded := make(map[string]string, len(env))
	for _, name := range sortedKeys(env) {
		if name == process.PortVariable {
			return nil, fmt.Errorf("env %s is set by aim, use port", name)
		}
		if !variableName.MatchString(name) {
			return nil, fmt.Errorf("env %q is not an environment variable name", name)
		}
		value, err := lookup.expand(env[name])
		if err != nil {
			return nil, fmt.Errorf("env %s: %w", name, err)
		}
		expanded[name] = value
	}
	return expanded, nil
}

func (lookup variableLookup) expand(text string) (string, error) {
	var firstErr error
	expanded := variableReference.ReplaceAllStringFunc(text, func(reference string) string {
		if strings.HasPrefix(reference, escapedVariablePrefix) {
			return reference[1:]
		}
		value, err := lookup.value(variableReference.FindStringSubmatch(reference)[1])
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return value
	})
	return expanded, firstErr
}

func (lookup variableLookup) value(name string) (string, error) {
	if !variableName.MatchString(name) {
		return "", fmt.Errorf("%q is not an environment variable name, write $${ for a literal ${", name)
	}
	value, ok := lookup(name)
	if !ok {
		return "", fmt.Errorf("environment variable %s is not set", name)
	}
	return value, nil
}

func assignments(env map[string]string) []string {
	var list []string
	for _, name := range sortedKeys(env) {
		list = append(list, name+"="+env[name])
	}
	return list
}
