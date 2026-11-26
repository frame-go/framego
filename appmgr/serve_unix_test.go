//go:build unix

package appmgr

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListenUnixModeFollowsUmask(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o027))
	path := filepath.Join(tempSocketDir(t), "test.sock")
	ln, err := listen("unix:" + path)
	require.NoError(t, err)
	defer ln.Close()

	info, err := os.Lstat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o750), info.Mode().Perm())
}

func TestListenUnixKeepsLiveSocket(t *testing.T) {
	path := filepath.Join(tempSocketDir(t), "test.sock")
	first, err := listen("unix:" + path)
	require.NoError(t, err)
	defer first.Close()

	second, err := listen("unix:" + path)
	if err == nil {
		_ = second.Close()
	}
	assert.ErrorIs(t, err, syscall.EADDRINUSE)

	conn, err := net.Dial("unix", path)
	require.NoError(t, err)
	defer conn.Close()
	accepted := make(chan error, 1)
	go func() {
		c, err := first.Accept()
		if err == nil {
			_ = c.Close()
		}
		accepted <- err
	}()
	select {
	case err := <-accepted:
		assert.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("the first listener accepted no connection")
	}
}
