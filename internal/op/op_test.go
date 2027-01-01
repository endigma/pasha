package op

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCredentials(t *testing.T) {
	t.Run("prefer the token when both sources are set", func(t *testing.T) {
		token, err := Credentials{Token: "token", FileToken: "from-file\n"}.resolve()
		require.NoError(t, err)
		assert.Equal(t, "token", token)
	})

	t.Run("use the token file without its newline when no token is set", func(t *testing.T) {
		token, err := Credentials{FileToken: "from-file\n"}.resolve()
		require.NoError(t, err)
		assert.Equal(t, "from-file", token)
	})

	t.Run("fail when no source has a token", func(t *testing.T) {
		_, err := Credentials{FileToken: "\n"}.resolve()
		require.Error(t, err)
	})
}

func TestReferenceNames(t *testing.T) {
	t.Run("are the titles when the titles are valid and unique", func(t *testing.T) {
		assert.Equal(t, []string{"GitHub", "deploy key-1.2"}, referenceNames([]entry{{"a", "GitHub"}, {"b", "deploy key-1.2"}}))
	})

	t.Run("are the IDs when the titles have other characters or are not unique", func(t *testing.T) {
		entries := []entry{{"a", "GitHub (work)"}, {"b", "x/y"}, {"c", "one,two"}, {"d", ""}, {"e", "Same"}, {"f", "same"}}
		assert.Equal(t, []string{"a", "b", "c", "d", "e", "f"}, referenceNames(entries))
	})
}
