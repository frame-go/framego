package appmgr

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/health/grpc_health_v1"

	"github.com/frame-go/framego/log"
)

// tempSocketDir returns a short temporary directory: t.TempDir can exceed the 104-byte limit of a unix socket path on
// macOS.
func tempSocketDir(t *testing.T) string {
	dir, err := os.MkdirTemp("", "fg")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestUnixSocketPath(t *testing.T) {
	for _, tc := range []struct {
		endpoint string
		path     string
		unix     bool
	}{
		{endpoint: "unix:///run/app/grpc.sock", path: "/run/app/grpc.sock", unix: true},
		{endpoint: "unix:/run/app/grpc.sock", path: "/run/app/grpc.sock", unix: true},
		{endpoint: "unix:run/grpc.sock", path: "run/grpc.sock", unix: true},
		{endpoint: ":9000", unix: false},
		{endpoint: "127.0.0.1:9000", unix: false},
		{endpoint: "localhost:9000", unix: false},
	} {
		path, unix := unixSocketPath(tc.endpoint)
		assert.Equal(t, tc.unix, unix, tc.endpoint)
		if tc.unix {
			assert.Equal(t, tc.path, path, tc.endpoint)
		}
	}
}

func TestListenTCP(t *testing.T) {
	ln, err := listen("127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	assert.Equal(t, "tcp", ln.Addr().Network())
}

func TestListenUnix(t *testing.T) {
	t.Run("listens on the socket", func(t *testing.T) {
		path := filepath.Join(tempSocketDir(t), "test.sock")
		ln, err := listen("unix://" + path)
		require.NoError(t, err)
		assert.Equal(t, "unix", ln.Addr().Network())
		fileInfo, err := os.Lstat(path)
		require.NoError(t, err)
		assert.NotZero(t, fileInfo.Mode()&os.ModeSocket)

		require.NoError(t, ln.Close())
		_, err = os.Lstat(path)
		assert.ErrorIs(t, err, os.ErrNotExist)
	})

	t.Run("replaces a stale socket file", func(t *testing.T) {
		path := filepath.Join(tempSocketDir(t), "test.sock")
		stale, err := net.Listen("unix", path)
		require.NoError(t, err)
		stale.(*net.UnixListener).SetUnlinkOnClose(false)
		require.NoError(t, stale.Close())
		_, err = os.Lstat(path)
		require.NoError(t, err)

		ln, err := listen("unix:" + path)
		require.NoError(t, err)
		defer ln.Close()
		conn, err := net.Dial("unix", path)
		require.NoError(t, err)
		_ = conn.Close()
	})

	t.Run("keeps a regular file", func(t *testing.T) {
		path := filepath.Join(tempSocketDir(t), "test.sock")
		require.NoError(t, os.WriteFile(path, []byte("data"), 0o644))

		_, err := listen("unix:" + path)
		require.Error(t, err)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "data", string(data))
	})
}

func TestServeGrpcOnUnixAndTCPEndpoints(t *testing.T) {
	logger := zerolog.Nop()
	log.Logger = &logger
	dir := tempSocketDir(t)
	socket := filepath.Join(dir, "grpc.sock")
	httpSocket := filepath.Join(dir, "http.sock")
	free, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	tcpEndpoint := free.Addr().String()
	require.NoError(t, free.Close())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mm := newDefaultMiddlewareManager()
	var services []Service
	for _, config := range []ServiceConfig{
		{Name: "unix", Endpoints: EndpointsConfig{Grpc: "unix://" + socket, Http: "unix://" + httpSocket}},
		{Name: "tcp", Endpoints: EndpointsConfig{Grpc: tcpEndpoint}},
	} {
		service, err := newService(ctx, nil, mm, &config)
		require.NoError(t, err)
		require.NoError(t, service.Run())
		services = append(services, service)
	}

	clients, err := newClientManager(ctx, mm, &ClientsConfig{Grpc: GrpcConfig{Servers: []GrpcServerConfig{
		{Name: "unix", Endpoint: "unix://" + socket},
		{Name: "tcp", Endpoint: tcpEndpoint},
	}}})
	require.NoError(t, err)
	for _, name := range []string{"unix", "tcp"} {
		resp, err := grpc_health_v1.NewHealthClient(clients.GetGrpcClientConn(name)).
			Check(ctx, &grpc_health_v1.HealthCheckRequest{})
		require.NoError(t, err, name)
		assert.Equal(t, grpc_health_v1.HealthCheckResponse_SERVING, resp.Status, name)
	}

	httpClient := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", httpSocket)
		},
	}}
	httpResp, err := httpClient.Get("http://unix/health/v1/check")
	require.NoError(t, err)
	body, err := io.ReadAll(httpResp.Body)
	require.NoError(t, err)
	require.NoError(t, httpResp.Body.Close())
	assert.Equal(t, http.StatusOK, httpResp.StatusCode)
	assert.JSONEq(t, `{"status":1}`, string(body))

	watch, err := grpc_health_v1.NewHealthClient(clients.GetGrpcClientConn("unix")).
		Watch(context.Background(), &grpc_health_v1.HealthCheckRequest{})
	require.NoError(t, err)
	resp, err := watch.Recv()
	require.NoError(t, err)
	assert.Equal(t, grpc_health_v1.HealthCheckResponse_SERVING, resp.Status)

	start := time.Now()
	cancel()
	for _, service := range services {
		service.Wait()
	}
	assert.Less(t, time.Since(start), 2*time.Second)
	_, err = watch.Recv()
	assert.Error(t, err)
	for _, path := range []string{socket, httpSocket} {
		_, err = os.Lstat(path)
		assert.ErrorIs(t, err, os.ErrNotExist, path)
	}
}

func TestHealthWatchEndsWhileAnotherIsOpen(t *testing.T) {
	logger := zerolog.Nop()
	log.Logger = &logger
	socket := filepath.Join(tempSocketDir(t), "grpc.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mm := newDefaultMiddlewareManager()
	service, err := newService(ctx, nil, mm, &ServiceConfig{Name: "unix", Endpoints: EndpointsConfig{Grpc: "unix://" + socket}})
	require.NoError(t, err)
	require.NoError(t, service.Run())
	clients, err := newClientManager(ctx, mm, &ClientsConfig{Grpc: GrpcConfig{Servers: []GrpcServerConfig{
		{Name: "unix", Endpoint: "unix://" + socket},
	}}})
	require.NoError(t, err)
	client := grpc_health_v1.NewHealthClient(clients.GetGrpcClientConn("unix"))

	firstCtx, firstCancel := context.WithCancel(context.Background())
	first, err := client.Watch(firstCtx, &grpc_health_v1.HealthCheckRequest{})
	require.NoError(t, err)
	_, err = first.Recv()
	require.NoError(t, err)
	second, err := client.Watch(context.Background(), &grpc_health_v1.HealthCheckRequest{})
	require.NoError(t, err)
	_, err = second.Recv()
	require.NoError(t, err)

	firstCancel()
	_, err = first.Recv()
	require.Error(t, err)
	time.Sleep(100 * time.Millisecond)
	resp, err := client.Check(ctx, &grpc_health_v1.HealthCheckRequest{})
	require.NoError(t, err)
	assert.Equal(t, grpc_health_v1.HealthCheckResponse_SERVING, resp.Status)
}
