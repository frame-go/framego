package appmgr

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveInstanceID(t *testing.T) {
	for _, tc := range []struct {
		name       string
		env        *string
		configured *int
		instanceID *int
	}{
		{name: "neither set uses hostname"},
		{name: "empty env uses hostname", env: new("")},
		{name: "config", configured: new(3), instanceID: new(3)},
		{name: "config zero", configured: new(0), instanceID: new(0)},
		{name: "empty env uses config", env: new(""), configured: new(3), instanceID: new(3)},
		{name: "env", env: new("5"), instanceID: new(5)},
		{name: "env over config", env: new("5"), configured: new(3), instanceID: new(5)},
		{name: "env zero over config", env: new("0"), configured: new(3), instanceID: new(0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env != nil {
				t.Setenv("INSTANCE_ID", *tc.env)
			} else {
				t.Setenv("INSTANCE_ID", "")
				require.NoError(t, os.Unsetenv("INSTANCE_ID"))
			}
			instanceID, err := resolveInstanceID(tc.configured)
			require.NoError(t, err)
			if tc.instanceID == nil {
				assert.Nil(t, instanceID)
				return
			}
			require.NotNil(t, instanceID)
			assert.Equal(t, *tc.instanceID, *instanceID)
		})
	}
}

func TestResolveInstanceIDInvalidEnv(t *testing.T) {
	t.Setenv("INSTANCE_ID", "10-1")
	_, err := resolveInstanceID(new(3))
	assert.Error(t, err)
}
