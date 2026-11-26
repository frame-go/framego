package health

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	"github.com/frame-go/framego/log"
)

func TestRunnerLastStatusDuringCheck(t *testing.T) {
	logger := zerolog.Nop()
	log.Logger = &logger
	r := NewRunner().(*runnerImpl)
	var failing atomic.Bool
	r.AddCheck("toggle", func(context.Context) error {
		if failing.Load() {
			return errors.New("down")
		}
		return nil
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 100 {
			failing.Store(i%2 == 1)
			r.runHealthCheck()
		}
	}()
	for {
		select {
		case <-done:
			return
		default:
			_ = r.LastStatus()
		}
	}
}

func TestRunnerStopTwice(t *testing.T) {
	r := NewRunner()
	r.Stop()
	assert.NotPanics(t, r.Stop)
	select {
	case <-r.StopChan():
	default:
		t.Fatal("StopChan is not closed after Stop")
	}
}
