package broken

import (
	"os"
	"testing"
	"time"
)

func TestLazy(t *testing.T) {
	t.Skip("not today")
	time.Sleep(time.Second)
	_ = os.Getenv("HHUB_DSN")
}
