package memory

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestEffectiveCollectionName_AutoSuffix verifies that the collection name is
// automatically suffixed with the embedder's dimension count when the caller
// does not explicitly set ChromemOptions.CollectionName. This is the
// 20260706 todo risk #3 fix: different-dimension models land in different
// collections, preventing chromem-go's dimension-lock from rejecting writes.
func TestEffectiveCollectionName_AutoSuffix(t *testing.T) {
	t.Run("empty CollectionName produces dimension suffix", func(t *testing.T) {
		assert.Equal(t, "memories_768", effectiveCollectionName(ChromemOptions{}, 768))
		assert.Equal(t, "memories_1024", effectiveCollectionName(ChromemOptions{}, 1024))
		assert.Equal(t, "memories_1536", effectiveCollectionName(ChromemOptions{}, 1536))
	})

	t.Run("explicit CollectionName used verbatim", func(t *testing.T) {
		assert.Equal(t, "custom_coll",
			effectiveCollectionName(ChromemOptions{CollectionName: "custom_coll"}, 768))
	})

	t.Run("different dims produce different names", func(t *testing.T) {
		name3 := effectiveCollectionName(ChromemOptions{}, 3)
		name4 := effectiveCollectionName(ChromemOptions{}, 4)
		assert.NotEqual(t, name3, name4,
			"different dimensions must produce different collection names")
	})
}
