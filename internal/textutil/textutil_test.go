package textutil

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFirstLine(t *testing.T) {
	assert.Empty(t, FirstLine(""))
	assert.Equal(t, "one", FirstLine("one"))
	assert.Equal(t, "one", FirstLine("\n one\r\ntwo"))
}

func TestPlural(t *testing.T) {
	assert.Equal(t, "files", Plural(0, "file", "files"))
	assert.Equal(t, "file", Plural(1, "file", "files"))
	assert.Equal(t, "files", Plural(2, "file", "files"))
}

func TestShortSHA(t *testing.T) {
	assert.Equal(t, "abc", ShortSHA("abc"))
	assert.Equal(t, "0123456", ShortSHA("0123456789"))
}
