package testkit_test

import (
	"os"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// The mock ACP agent and the mock CLI are this test binary, re-executed.
func TestMain(m *testing.M) { os.Exit(testkit.Main(m)) }
