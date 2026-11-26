package health

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
)

type testReporter struct {
	ch   chan Status
	stop chan struct{}
}

func (r *testReporter) LastStatus() Status {
	return Status{State: StateHealthy}
}

func (r *testReporter) StatusReportChan() chan Status {
	return r.ch
}

func (r *testReporter) StopChan() <-chan struct{} {
	return r.stop
}

type testWatchStream struct {
	grpc.ServerStream
	ctx  context.Context
	sent chan grpc_health_v1.HealthCheckResponse_ServingStatus
}

func (s *testWatchStream) Context() context.Context {
	return s.ctx
}

func (s *testWatchStream) Send(resp *grpc_health_v1.HealthCheckResponse) error {
	s.sent <- resp.Status
	return nil
}

func TestWatchSendsInitialAndLatestStatus(t *testing.T) {
	reporter := &testReporter{ch: make(chan Status, 1)}
	s := NewServer(reporter)
	ctx, cancel := context.WithCancel(context.Background())
	stream := &testWatchStream{ctx: ctx, sent: make(chan grpc_health_v1.HealthCheckResponse_ServingStatus, 1)}
	done := make(chan error)
	go func() {
		done <- s.Watch(&grpc_health_v1.HealthCheckRequest{}, stream)
	}()

	assert.Equal(t, grpc_health_v1.HealthCheckResponse_SERVING, <-stream.sent)
	reporter.ch <- Status{State: StateUnhealthy}
	assert.Equal(t, grpc_health_v1.HealthCheckResponse_NOT_SERVING, <-stream.sent)

	cancel()
	select {
	case err := <-done:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("Watch did not return after its context was canceled")
	}
}

func TestWatchReturnsWhenReporterStops(t *testing.T) {
	reporter := &testReporter{ch: make(chan Status, 1), stop: make(chan struct{})}
	s := NewServer(reporter)
	stream := &testWatchStream{ctx: context.Background(), sent: make(chan grpc_health_v1.HealthCheckResponse_ServingStatus, 1)}
	done := make(chan error)
	go func() {
		done <- s.Watch(&grpc_health_v1.HealthCheckRequest{}, stream)
	}()
	assert.Equal(t, grpc_health_v1.HealthCheckResponse_SERVING, <-stream.sent)

	close(reporter.stop)
	select {
	case err := <-done:
		assert.Equal(t, codes.Unavailable, status.Code(err))
	case <-time.After(time.Second):
		t.Fatal("Watch did not return after its reporter stopped")
	}
}

func TestRemoveStatusChanKeepsOtherWatchers(t *testing.T) {
	s := NewServer(&testReporter{ch: make(chan Status, 1)}).(*healthServer)
	first := s.newStatusChan()
	second := s.newStatusChan()
	third := s.newStatusChan()

	s.removeStatusChan(first)
	assert.Equal(t, []chan Status{second, third}, s.statusChans)
}

func TestBroadcastKeepsNewestStatus(t *testing.T) {
	reporter := &testReporter{ch: make(chan Status)}
	s := NewServer(reporter).(*healthServer)
	// The watcher never reads: its channel holds the initial status when the two reports arrive.
	ch := s.newStatusChan()
	reporter.ch <- Status{State: StateUnhealthy, Source: "first"}
	reporter.ch <- Status{State: StateUnhealthy, Source: "second"}

	var left Status
	assert.Eventually(t, func() bool {
		s.statusReportLock.Lock()
		defer s.statusReportLock.Unlock()
		left = <-ch
		ch <- left
		return left.Source == "second"
	}, time.Second, time.Millisecond)
	assert.EqualValues(t, StateUnhealthy, left.State)
}

func TestRemoveStatusChanWhileStatusIsBroadcast(t *testing.T) {
	reporter := &testReporter{ch: make(chan Status, 1)}
	s := NewServer(reporter).(*healthServer)
	// The new channel holds the initial status, so it is full when the next status is broadcast.
	ch := s.newStatusChan()
	reporter.ch <- Status{State: StateUnhealthy}
	require.Eventually(t, func() bool { return len(reporter.ch) == 0 }, time.Second, time.Millisecond)
	time.Sleep(10 * time.Millisecond)

	done := make(chan struct{})
	go func() {
		s.removeStatusChan(ch)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("removeStatusChan blocked while a status was broadcast")
	}
}
