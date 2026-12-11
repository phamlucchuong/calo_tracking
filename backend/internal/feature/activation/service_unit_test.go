package activation

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRandomCode_Format(t *testing.T) {
	code, err := randomCode(12)
	require.NoError(t, err)
	// 12 ký tự nhóm 4-4-4 => "XXXX-XXXX-XXXX" dài 14.
	assert.Equal(t, 14, len(code))
	parts := strings.Split(code, "-")
	require.Len(t, parts, 3)
	for _, p := range parts {
		assert.Len(t, p, 4)
		for _, r := range p {
			assert.Contains(t, "ABCDEFGHJKLMNPQRSTUVWXYZ23456789", string(r))
		}
	}
}

func TestNormalizeCode(t *testing.T) {
	assert.Equal(t, "ABCD-1234", normalizeCode("  abcd-1234 "))
	assert.Equal(t, "", normalizeCode("   "))
}
