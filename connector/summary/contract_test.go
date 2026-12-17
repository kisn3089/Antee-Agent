package summary_test

import (
	"testing"

	"antee/connector/summary"
	"antee/connector/summary/summarytest"
)

func TestDefaultContract(t *testing.T) {
	summarytest.Check(t, summary.Default(), summary.Default().Vocabulary())
}
