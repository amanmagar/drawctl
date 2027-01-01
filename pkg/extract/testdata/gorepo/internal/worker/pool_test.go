package worker

import (
	"os"
	"testing"

	"github.com/acme/gorepo/internal/mocks"
)

func TestPool(t *testing.T) {
	_ = os.Getenv("TEST_ONLY_ENV")
	_ = mocks.MockRunner{}
}
