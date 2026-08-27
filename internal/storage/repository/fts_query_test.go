package repository

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestFTSMatchExpr pins the FTS5 MATCH sanitization: tokens containing query
// grammar characters ('-', ':', quotes) must be quoted into literal phrases —
// modernc/sqlite ≥ v1.56 rejects bare tokens with '-' as column-filter
// syntax. Plain word/CJK tokens pass through unchanged so multi-term queries
// keep their implicit-AND semantics.
func TestFTSMatchExpr(t *testing.T) {
	assert.Equal(t, "", ftsMatchExpr(""))
	assert.Equal(t, "", ftsMatchExpr("   "))
	assert.Equal(t, "golang", ftsMatchExpr("golang"))
	assert.Equal(t, "消息队列", ftsMatchExpr("消息队列"))
	assert.Equal(t, `"nonexistent-keyword"`, ftsMatchExpr("nonexistent-keyword"))
	assert.Equal(t, `"col:value"`, ftsMatchExpr("col:value"))
	assert.Equal(t, `say """hi"""`, ftsMatchExpr(`say "hi"`))
	assert.Equal(t, "channels concurrency", ftsMatchExpr("channels concurrency"))
	assert.Equal(t, `采用 "kafka-streams"`, ftsMatchExpr("采用 kafka-streams"))
}
