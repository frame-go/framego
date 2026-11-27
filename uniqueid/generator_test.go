package uniqueid

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testKey = []byte("0123456789abcdef")

func nodeIDOf(t *testing.T, g Generator) uint64 {
	impl, ok := g.(*generatorImpl)
	require.True(t, ok)
	return (impl.snowflakeID() >> stepBits) & (-1 ^ (-1 << nodeBits))
}

func TestNewGeneratorFromInstanceID(t *testing.T) {
	for _, instanceID := range []int{0, 1, 63} {
		g, err := NewGeneratorFromInstanceID(testKey, 3, instanceID)
		require.NoError(t, err)
		assert.Equal(t, uint64(3<<instanceIDBits|instanceID), nodeIDOf(t, g))
		assert.Greater(t, uint64(g.NewID()), uint64(maxReservedId))
	}
}

func TestNewGeneratorFromInstanceIDOverflow(t *testing.T) {
	for _, tc := range []struct {
		serviceID  int
		instanceID int
		err        string
	}{
		{serviceID: 3, instanceID: -1, err: "instance_id_overflow"},
		{serviceID: 3, instanceID: 64, err: "instance_id_overflow"},
		{serviceID: -1, instanceID: 0, err: "service_id_overflow"},
		{serviceID: 64, instanceID: 0, err: "service_id_overflow"},
	} {
		_, err := NewGeneratorFromInstanceID(testKey, tc.serviceID, tc.instanceID)
		assert.EqualError(t, err, tc.err, "service %d instance %d", tc.serviceID, tc.instanceID)
	}
}

func TestNewGeneratorFromHostNameDebug(t *testing.T) {
	g, err := NewGeneratorFromHostName(testKey, 3, true)
	require.NoError(t, err)
	assert.Equal(t, uint64(3<<instanceIDBits), nodeIDOf(t, g))
	assert.Greater(t, uint64(g.NewID()), uint64(maxReservedId))

	_, err = NewGeneratorFromHostName(testKey, 64, true)
	assert.EqualError(t, err, "service_id_overflow")
}
