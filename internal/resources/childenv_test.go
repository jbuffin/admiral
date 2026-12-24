package resources_test

import (
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/resources"
	"github.com/jbuffin/admiral/internal/ships"
)

func TestEnvHelper(t *testing.T) { childenvtest.RecordIfAsked(t) }

func TestACheckCommandStartsFromTheBaseEnvironment(t *testing.T) {
	argv, read := childenvtest.Recorder(t)
	cfg := &config.Config{Resources: map[string]config.Resource{"a": {Capacity: 1, Check: argv}}}
	set := resources.New(resources.Options{Config: func() *config.Config { return cfg },
		Ships: func() []ships.Ship { return nil }, OnChange: func() {}})
	childenvtest.Fresh(t)
	set.CheckNow()
	childenvtest.Check(t, "a resource's check", read())
}
