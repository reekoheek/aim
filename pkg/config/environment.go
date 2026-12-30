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

func expandArgs(args []string, port int) ([]string, error) {
	expanded := make([]string, len(args))
	for i, arg := range args {
		value, err := expandVariables(arg, port)
		if err != nil {
			return nil, fmt.Errorf("argument %q: %w", arg, err)
		}
		expanded[i] = value
	}
	return expanded, nil
}

func expandVariables(text string, port int) (string, error) {
	var firstErr error
	expanded := variableReference.ReplaceAllStringFunc(text, func(reference string) string {
		if strings.HasPrefix(reference, escapedVariablePrefix) {
			return reference[1:]
		}
		value, err := variableValue(variableReference.FindStringSubmatch(reference)[1], port)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return value
	})
	return expanded, firstErr
}

func variableValue(name string, port int) (string, error) {
	switch {
	case name == process.HostVariable:
		return process.DefaultHost, nil
	case name == process.PortVariable:
		return strconv.Itoa(port), nil
	case !variableName.MatchString(name):
		return "", fmt.Errorf("%q is not an environment variable name, write $${ for a literal ${", name)
	}
	value, ok := os.LookupEnv(name)
	if !ok {
		return "", fmt.Errorf("environment variable %s is not set", name)
	}
	return value, nil
}
