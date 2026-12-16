package summary_test

import (
	"testing"

	"antee/connector/summary"
	"antee/connector/summary/summarytest"
)

func TestRulesContract(t *testing.T) { summarytest.Check(t, summary.Rules{}) }

func TestDefaultContract(t *testing.T) { summarytest.Check(t, summary.Default()) }
