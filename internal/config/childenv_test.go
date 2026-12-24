package config

import (
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
)

func TestADocksAndAFleetsChildrenStartFromTheBaseEnvironment(t *testing.T) {
	childenvtest.Fresh(t)
	childenvtest.Check(t, "a harness's child", Harness{Env: map[string]string{"A": "1"}}.Environ())
	childenvtest.Check(t, "a fleet's child", Fleet{Env: map[string]string{"A": "1"}}.Environ())
}
