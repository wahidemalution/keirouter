package connectors

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCNYRateRegistry(t *testing.T) {
	RegisterDynamicProvider(DynamicProvider{ID: "custom-openai-wegoo-cny", BalanceCNY: true, CNYRate: 6.3314})
	RegisterDynamicProvider(DynamicProvider{ID: "custom-openai-usd-cny"})
	t.Cleanup(func() {
		UnregisterDynamicProvider("custom-openai-wegoo-cny")
		UnregisterDynamicProvider("custom-openai-usd-cny")
	})

	rate, isCNY := CNYRate("custom-openai-wegoo-cny")
	require.True(t, isCNY)
	require.Equal(t, 6.3314, rate)

	rate, isCNY = CNYRate("custom-openai-usd-cny")
	require.False(t, isCNY)
	require.Zero(t, rate)

	_, isCNY = CNYRate("openai")
	require.False(t, isCNY)

	SetCNYRate("custom-openai-wegoo-cny", 6.5)
	rate, _ = CNYRate("custom-openai-wegoo-cny")
	require.Equal(t, 6.5, rate)
}
