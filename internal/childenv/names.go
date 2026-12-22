package childenv

import (
	"slices"
	"strings"
)

// SameName reports whether a and b name one variable; Windows ignores case.
func SameName(a, b string) bool {
	if system, _ := current(); system == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// HasPrefix reports whether name starts with prefix, matched as SameName does.
func HasPrefix(name, prefix string) bool {
	return len(name) >= len(prefix) && SameName(name[:len(prefix)], prefix)
}

// Listed reports whether name is one of names.
func Listed(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return SameName(n, name) })
}

// Lookup finds name in an environment block, where the last entry wins.
func Lookup(env []string, name string) (string, bool) {
	for _, kv := range slices.Backward(env) {
		if k, v, ok := strings.Cut(kv, "="); ok && SameName(k, name) {
			return v, true
		}
	}
	return "", false
}

// Get is env's value for name, under its own spelling first and else any that names it.
func Get(env map[string]string, name string) (string, bool) {
	if v, ok := env[name]; ok {
		return v, true
	}
	for k, v := range env {
		if SameName(k, name) {
			return v, true
		}
	}
	return "", false
}

// Has reports whether env holds name in any spelling.
func Has(env map[string]string, name string) bool {
	_, ok := Get(env, name)
	return ok
}

// Delete removes every spelling of each name from env.
func Delete(env map[string]string, names ...string) {
	for k := range env {
		if Listed(names, k) {
			delete(env, k)
		}
	}
}

// Set gives name the value and removes its other spellings.
func Set(env map[string]string, name, value string) {
	Delete(env, name)
	env[name] = value
}
