package docker

import "strings"

var secretHints = []string{"PASS", "SECRET", "TOKEN", "KEY", "PWD", "CREDENTIAL", "PRIVATE", "AUTH", "DSN", "CONNECTION_STRING"}

// LooksSecret reports whether an environment variable name suggests a secret value.
func LooksSecret(name string) bool {
	u := strings.ToUpper(name)
	for _, h := range secretHints {
		if strings.Contains(u, h) {
			return true
		}
	}
	return false
}

// SplitEnv splits "NAME=value" into its parts.
func SplitEnv(kv string) (name, value string) {
	name, value, _ = strings.Cut(kv, "=")
	return name, value
}
